package provider

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// keywordValidator accepts the choices of a keyword attribute in any case and marks the attribute for keywordResource
// and the lookups, so resources and SQL renderers see only the canonical spelling.
type keywordValidator struct {
	validator.String

	// choices are the canonical spellings.
	choices []string
}

// keywordOneOf validates an attribute that holds one of a fixed set of SQL keywords, in any case.
func keywordOneOf(choices ...string) validator.String {
	return keywordValidator{String: stringvalidator.OneOfCaseInsensitive(choices...), choices: choices}
}

// replaceKeyword replaces the object when a keyword changes, but records another case of the same keyword in place.
func replaceKeyword() planmodifier.String {
	const description = "Changing the keyword replaces the object; another case of the same keyword does not."

	return stringplanmodifier.RequiresReplaceIf(keywordChanged, description, description)
}

// keywordChoices returns the canonical spellings of a keyword attribute, or nil for any other attribute.
func keywordChoices(validators []validator.String) []string {
	for _, candidate := range validators {
		if keyword, ok := candidate.(keywordValidator); ok {
			return keyword.choices
		}
	}

	return nil
}

// keywordCanonicalChoice returns the choice that value spells in any case, or value itself.
func keywordCanonicalChoice(value string, choices []string) string {
	for _, choice := range choices {
		if strings.EqualFold(value, choice) {
			return choice
		}
	}

	return value
}

// keywordPaths maps the dotted schema path of every keyword attribute, such as column.encoding, to its choices.
type keywordPaths map[string][]string

// collect adds the keyword attributes of one object level and its nested blocks.
func (p keywordPaths) collect(prefix string, attributes map[string]schema.Attribute, blocks map[string]schema.Block) {
	for name, attribute := range attributes {
		if text, ok := attribute.(schema.StringAttribute); ok {
			if choices := keywordChoices(text.Validators); choices != nil {
				p[prefix+name] = choices
			}
		}
	}

	for name, block := range blocks {
		switch block := block.(type) {
		case schema.SingleNestedBlock:
			p.collect(prefix+name+".", block.Attributes, block.Blocks)
		case schema.ListNestedBlock:
			p.collect(prefix+name+".", block.NestedObject.Attributes, block.NestedObject.Blocks)
		case schema.SetNestedBlock:
			p.collect(prefix+name+".", block.NestedObject.Attributes, block.NestedObject.Blocks)
		}
	}
}

// transform rewrites the known values of keyword attributes.
func (p keywordPaths) transform(value tftypes.Value, rewrite func(path *tftypes.AttributePath, text string, choices []string) string) tftypes.Value {
	rewritten, err := tftypes.Transform(value, func(path *tftypes.AttributePath, value tftypes.Value) (tftypes.Value, error) {
		if !value.Type().Is(tftypes.String) || value.IsNull() || !value.IsKnown() {
			return value, nil
		}

		var names []string

		for _, step := range path.Steps() {
			if name, ok := step.(tftypes.AttributeName); ok {
				names = append(names, string(name))
			}
		}

		choices, ok := p[strings.Join(names, ".")]
		if !ok {
			return value, nil
		}

		var text string
		if err := value.As(&text); err != nil {
			return value, err
		}

		return tftypes.NewValue(tftypes.String, rewrite(path, text, choices)), nil
	})
	if err != nil {
		return value
	}

	return rewritten
}

// canonical spells every keyword canonically.
func (p keywordPaths) canonical(value tftypes.Value) tftypes.Value {
	return p.transform(value, func(_ *tftypes.AttributePath, text string, choices []string) string {
		return keywordCanonicalChoice(text, choices)
	})
}

// restore spells every keyword that value shares with configured the way configured does.
func (p keywordPaths) restore(value, configured tftypes.Value) tftypes.Value {
	return p.transform(value, func(path *tftypes.AttributePath, text string, _ []string) string {
		found, _, err := tftypes.WalkAttributePath(configured, path)
		if err != nil {
			return text
		}

		var spelled string
		if prior, ok := found.(tftypes.Value); !ok || prior.IsNull() || !prior.IsKnown() || prior.As(&spelled) != nil || !strings.EqualFold(spelled, text) {
			return text
		}

		return spelled
	})
}

// keywordResource lets configuration spell keywords in any case. The wrapped resource plans, compares, and renders
// canonical keywords only, while plans and state keep the configured spelling, as Terraform requires.
type keywordResource struct {
	resource.Resource

	// keywords locates the keyword attributes of the wrapped resource.
	keywords keywordPaths
}

var (
	_ resource.ResourceWithConfigure      = (*keywordResource)(nil)
	_ resource.ResourceWithValidateConfig = (*keywordResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*keywordResource)(nil)
	_ resource.ResourceWithImportState    = (*keywordResource)(nil)
	_ resource.ResourceWithUpgradeState   = (*keywordResource)(nil)
	_ resource.ResourceWithMoveState      = (*keywordResource)(nil)
)

// withKeywords wraps the factories of resources that have keyword attributes.
func withKeywords(factories []func() resource.Resource) []func() resource.Resource {
	for i, factory := range factories {
		var response resource.SchemaResponse
		factory().Schema(context.Background(), resource.SchemaRequest{}, &response)

		keywords := keywordPaths{}
		keywords.collect("", response.Schema.Attributes, response.Schema.Blocks)

		if len(keywords) != 0 {
			factories[i] = func() resource.Resource { return &keywordResource{Resource: factory(), keywords: keywords} }
		}
	}

	return factories
}

// Configure passes the provider connection to the wrapped resource.
func (r *keywordResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if inner, ok := r.Resource.(resource.ResourceWithConfigure); ok {
		inner.Configure(ctx, req, resp)
	}
}

// ValidateConfig validates canonical keywords.
func (r *keywordResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	if inner, ok := r.Resource.(resource.ResourceWithValidateConfig); ok {
		req.Config.Raw = r.keywords.canonical(req.Config.Raw)
		inner.ValidateConfig(ctx, req, resp)
	}
}

// ModifyPlan plans with canonical keywords and returns the configured spelling.
func (r *keywordResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	inner, ok := r.Resource.(resource.ResourceWithModifyPlan)
	if !ok {
		return
	}

	configured := req.Plan.Raw
	req.Config.Raw, req.State.Raw, req.Plan.Raw = r.keywords.canonical(req.Config.Raw), r.keywords.canonical(req.State.Raw), r.keywords.canonical(configured)
	resp.Plan.Raw = r.keywords.canonical(resp.Plan.Raw)
	inner.ModifyPlan(ctx, req, resp)
	resp.Plan.Raw = r.keywords.restore(resp.Plan.Raw, configured)
}

// Create creates with canonical keywords and records the planned spelling.
func (r *keywordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	planned := req.Plan.Raw
	req.Config.Raw, req.Plan.Raw = r.keywords.canonical(req.Config.Raw), r.keywords.canonical(planned)
	r.Resource.Create(ctx, req, resp)
	resp.State.Raw = r.keywords.restore(resp.State.Raw, planned)
}

// Read keeps the recorded spelling of every keyword the catalog still reports.
func (r *keywordResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	recorded := req.State.Raw
	req.State.Raw = r.keywords.canonical(recorded)
	r.Resource.Read(ctx, req, resp)
	resp.State.Raw = r.keywords.restore(resp.State.Raw, recorded)
}

// Update compares canonical keywords, so a plan that only respells one runs no SQL, and records the planned spelling.
func (r *keywordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	planned, recorded := req.Plan.Raw, resp.State.Raw
	req.Config.Raw, req.State.Raw, req.Plan.Raw = r.keywords.canonical(req.Config.Raw), r.keywords.canonical(req.State.Raw), r.keywords.canonical(planned)
	r.Resource.Update(ctx, req, resp)

	if resp.Diagnostics.HasError() {
		planned = recorded
	}

	resp.State.Raw = r.keywords.restore(resp.State.Raw, planned)
}

// Delete deletes with canonical keywords.
func (r *keywordResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	req.State.Raw = r.keywords.canonical(req.State.Raw)
	r.Resource.Delete(ctx, req, resp)
}

// ImportState reads keywords of an import ID in any case and records their canonical spelling.
func (r *keywordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	inner, ok := r.Resource.(resource.ResourceWithImportState)
	if !ok {
		resp.Diagnostics.AddError("Import not supported", "This resource does not support import.")
		return
	}

	var fields map[string]string
	if json.Unmarshal([]byte(req.ID), &fields) == nil && fields != nil {
		for name, value := range fields {
			fields[name] = keywordCanonicalChoice(value, r.keywords[name])
		}

		req.ID = identity(fields).ValueString()
	}

	inner.ImportState(ctx, req, resp)
}

// UpgradeState returns the upgraders of the wrapped resource.
func (r *keywordResource) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	if inner, ok := r.Resource.(resource.ResourceWithUpgradeState); ok {
		return inner.UpgradeState(ctx)
	}

	return nil
}

// MoveState returns the state movers of the wrapped resource.
func (r *keywordResource) MoveState(ctx context.Context) []resource.StateMover {
	if inner, ok := r.Resource.(resource.ResourceWithMoveState); ok {
		return inner.MoveState(ctx)
	}

	return nil
}

// keywordSelectors returns the choices of the keyword attributes among a data source's selectors or filters.
func keywordSelectors(attributes map[string]datasourceschema.Attribute) map[string][]string {
	keywords := map[string][]string{}

	for name, attribute := range attributes {
		if text, ok := attribute.(datasourceschema.StringAttribute); ok {
			if choices := keywordChoices(text.Validators); choices != nil {
				keywords[name] = choices
			}
		}
	}

	return keywords
}

// canonicalSelectors spells the keyword selectors in data canonically and returns the configured values, which the
// data source reports.
func canonicalSelectors(data *types.Object, keywords map[string][]string) map[string]types.String {
	configured := map[string]types.String{}

	for name, choices := range keywords {
		value, ok := data.Attributes()[name].(types.String)
		if !ok || value.IsNull() || value.IsUnknown() {
			continue
		}

		configured[name] = value
		lookupValue(data, name, types.StringValue(keywordCanonicalChoice(value.ValueString(), choices)))
	}

	return configured
}
