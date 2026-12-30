package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// stateVersion is the schema version of every resource since version 0.8; earlier state has version 0.
const stateVersion = 1

// renamedAttributes maps the attribute names that version 0.8 retired to their replacements: a reference to another
// object is named after what it is, and name is an object's own name. IDs use the same keys.
var renamedAttributes = map[string]string{
	"database_name":   "database",
	"schema_name":     "schema",
	"datashare_name":  "datashare",
	"share_name":      "datashare",
	"policy_name":     "policy",
	"language_name":   "language",
	"object_name":     "object",
	"column_name":     "column",
	"constraint_name": "constraint",
	"iam_role":        "iam_role_arn",
}

// renamedAttributesWithObject returns renamedAttributes for a resource whose object_name always named one kind of
// object, which therefore has a more specific name than object.
func renamedAttributesWithObject(name string) map[string]string {
	names := maps.Clone(renamedAttributes)
	names["object_name"] = name

	return names
}

// UpgradeState upgrades version 0 state of every resource; resources whose names or types changed differently override
// it.
func (r *resourceClient) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return stateUpgraders(renamedAttributes, nil)
}

// stateUpgraders upgrades version 0 state to the attributes in names. convert optionally rewrites values whose
// type changed.
func stateUpgraders(names map[string]string, convert func(map[string]json.RawMessage) error) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{0: {
		StateUpgrader: func(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
			value, err := convertState(req.RawState, resp.State.Schema.Type().TerraformType(ctx), names, convert)
			if err != nil {
				resp.Diagnostics.AddError("Upgrade resource state", err.Error())
				return
			}

			resp.State.Raw = value
		},
	}}
}

// convertState decodes version 0 state into target after renaming its attributes and ID keys.
func convertState(raw *tfprotov6.RawState, target tftypes.Type, names map[string]string, convert func(map[string]json.RawMessage) error) (tftypes.Value, error) {
	if raw == nil || len(raw.JSON) == 0 {
		return tftypes.Value{}, fmt.Errorf("the prior state is not JSON")
	}

	var attributes map[string]json.RawMessage
	if err := json.Unmarshal(raw.JSON, &attributes); err != nil {
		return tftypes.Value{}, fmt.Errorf("decode the prior state: %w", err)
	}

	if err := convertStateID(attributes, names); err != nil {
		return tftypes.Value{}, err
	}

	for before, after := range names {
		if value, present := attributes[before]; present {
			attributes[after] = value
			delete(attributes, before)
		}
	}

	if convert != nil {
		if err := convert(attributes); err != nil {
			return tftypes.Value{}, err
		}
	}

	encoded, err := json.Marshal(attributes)
	if err != nil {
		return tftypes.Value{}, fmt.Errorf("encode the upgraded state: %w", err)
	}

	upgraded := tfprotov6.RawState{JSON: encoded}

	return upgraded.UnmarshalWithOpts(target, tfprotov6.UnmarshalOpts{ValueFromJSONOpts: tftypes.ValueFromJSONOpts{IgnoreUndefinedAttributes: true}})
}

// convertStateID renames the keys of the recorded ID. Before version 0.5, IDs also named the warehouse and the
// administration database; the latter is dropped unless the resource itself records its database under that name.
func convertStateID(attributes map[string]json.RawMessage, names map[string]string) error {
	return updateStateID(attributes, func(fields map[string]string) {
		for _, field := range warehouseIdentityFields {
			if _, present := fields[field]; !present {
				continue
			}

			delete(fields, field)

			if _, owned := attributes["database"]; !owned {
				delete(fields, "database")
			}
		}

		for before, after := range names {
			if value, present := fields[before]; present {
				fields[after] = value
				delete(fields, before)
			}
		}
	})
}

// updateStateID changes the fields of the recorded ID, if there is one.
func updateStateID(attributes map[string]json.RawMessage, change func(fields map[string]string)) error {
	var id *string
	if recorded, present := attributes["id"]; present {
		if err := json.Unmarshal(recorded, &id); err != nil {
			return fmt.Errorf("decode the recorded ID: %w", err)
		}
	}

	if id == nil {
		return nil
	}

	var fields map[string]string
	if err := json.Unmarshal([]byte(*id), &fields); err != nil {
		return fmt.Errorf("decode the recorded ID %q: %w", *id, err)
	}

	change(fields)

	encoded, err := json.Marshal(identity(fields).ValueString())
	attributes["id"] = encoded

	return err
}
