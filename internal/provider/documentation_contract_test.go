package provider

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDocsExistForEveryRegisteredType requires a generated page, a template, and examples for each resource and data source.
func TestDocsExistForEveryRegisteredType(t *testing.T) {
	root := filepath.Join("..", "..")
	p := New("test")()

	var resources, dataSources []string

	for _, factory := range p.Resources(context.Background()) {
		var metadata resource.MetadataResponse
		factory().Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "redshift"}, &metadata)
		resources = append(resources, metadata.TypeName)
	}

	for _, factory := range p.DataSources(context.Background()) {
		var metadata datasource.MetadataResponse
		factory().Metadata(context.Background(), datasource.MetadataRequest{ProviderTypeName: "redshift"}, &metadata)
		dataSources = append(dataSources, metadata.TypeName)
	}

	for _, category := range []struct {
		dir      string
		types    []string
		examples []string
	}{
		{"resources", resources, []string{"resource.tf", "import.tf", "import.sh"}},
		{"data-sources", dataSources, []string{"data-source.tf"}},
	} {
		const heading = "## SQL Statements"

		pages, err := filepath.Glob(filepath.Join(root, "docs", category.dir, "*.md"))
		require.NoError(t, err)
		assert.Len(t, pages, len(category.types), "docs/%s must contain exactly one page per registered type", category.dir)

		for _, typeName := range category.types {
			name := strings.TrimPrefix(typeName, "redshift_")

			files := []string{
				filepath.Join("docs", category.dir, name+".md"),
				filepath.Join("templates", category.dir, name+".md.tmpl"),
			}
			for _, example := range category.examples {
				files = append(files, filepath.Join("examples", category.dir, typeName, example))
			}

			for _, file := range files {
				assert.FileExists(t, filepath.Join(root, file), "%s requires %s", typeName, file)
			}

			template, err := os.ReadFile(filepath.Join(root, "templates", category.dir, name+".md.tmpl"))
			if assert.NoError(t, err) {
				introduction := heading + "\n\n"
				if category.dir == "resources" {
					introduction += "Simplified SQL used by the provider to manage this resource.\n\n"
				} else {
					introduction += "Simplified SQL used by the provider to read this data source.\n\n"
				}

				assert.Contains(t, string(template), introduction+"```sql\n", "%s must introduce its SQL summary with %q", typeName, heading)

				assert.Contains(t, string(template), "<!-- markdownlint-enable MD012 MD013 MD022 MD033 -->\n\n"+heading+"\n",
					"%s must place its SQL summary immediately after the schema", typeName)

				_, summary, found := strings.Cut(string(template), introduction+"```sql\n")
				if found {
					summary, _, _ = strings.Cut(summary, "\n```")

					lines := strings.Split(summary, "\n")
					for i, line := range lines {
						if line != "" && !strings.HasPrefix(line, "-- ") {
							assert.True(t, i > 0 && strings.HasPrefix(lines[i-1], "-- "),
								"%s SQL statement needs a purpose comment: %s", typeName, line)
						}
					}
				}

				if category.dir == "resources" {
					_, section, found := strings.Cut(string(template), "\n## Import\n")
					if assert.True(t, found, "%s requires an Import section", typeName) {
						block := `{{ tffile "examples/resources/` + typeName + `/import.tf" }}`
						cli := `{{ codefile "shell" "examples/resources/` + typeName + `/import.sh" }}`
						assert.Contains(t, section, importBlockIntroduction+"\n\n"+block, typeName)
						assert.Contains(t, section, importCLIIntroduction+"\n\n"+cli, typeName)
						assert.Less(t, strings.Index(section, block), strings.Index(section, cli), typeName)
					}
				}
			}
		}
	}
}

// TestTerraformSnippetsSeparateBlocks requires a blank line between a closing brace and the next block in the
// examples and template snippets, because documentation pages render them as written and adjacent blocks run together.
func TestTerraformSnippetsSeparateBlocks(t *testing.T) {
	for name, lines := range terraformSnippets(t) {
		for i := 1; i < len(lines); i++ {
			if strings.TrimSpace(lines[i-1]) == "}" && blockHeader.MatchString(lines[i]) {
				assert.Fail(t, "blocks need a blank line between them", "%s:%d: %s", name, i+1, strings.TrimSpace(lines[i]))
			}
		}
	}
}

// TestExampleTypeNamesAreUppercase keeps the documented type spelling consistent with what the provider reports.
// Values that are not SQL types, such as an IAM principal type, are skipped because the type parser rejects them.
func TestExampleTypeNamesAreUppercase(t *testing.T) {
	for name, lines := range terraformSnippets(t) {
		for i, line := range lines {
			for _, value := range exampleTypeValues(line) {
				if _, err := sqlclient.TypeName(value); err == nil && value != strings.ToUpper(value) {
					assert.Fail(t, "type names in examples are UPPERCASE", "%s:%d: %q", name, i+1, value)
				}
			}
		}
	}
}

// exampleTypeValues returns the quoted values of type-bearing arguments on one HCL line.
func exampleTypeValues(line string) []string {
	var values []string
	if match := typeArgument.FindStringSubmatch(line); match != nil {
		values = append(values, match[1])
	}

	if match := argumentsList.FindStringSubmatch(line); match != nil {
		for _, quoted := range quotedValue.FindAllStringSubmatch(match[1], -1) {
			values = append(values, quoted[1])
		}
	}

	return values
}

var (
	// typeArgument captures a type or return_type value in an example.
	typeArgument = regexp.MustCompile(`\b(?:type|return_type)\s*=\s*"([^"]+)"`)
	// argumentsList captures the elements of an arguments list in an example.
	argumentsList = regexp.MustCompile(`\barguments\s*=\s*\[([^\]]*)\]`)
	// quotedValue captures each quoted string of a list.
	quotedValue = regexp.MustCompile(`"([^"]+)"`)
)

// terraformSnippets returns per-type documentation examples and template snippets, keyed by file and snippet number.
// The standalone complete example is validated separately by Terraform.
func terraformSnippets(t *testing.T) map[string][]string {
	t.Helper()

	root := filepath.Join("..", "..")
	snippets := map[string][]string{}
	examples, err := filepath.Glob(filepath.Join(root, "examples", "*", "*", "*.tf"))
	require.NoError(t, err)

	for _, file := range examples {
		content, err := os.ReadFile(file)
		require.NoError(t, err)

		snippets[file] = strings.Split(string(content), "\n")
	}

	templates, err := filepath.Glob(filepath.Join(root, "templates", "*", "*.md.tmpl"))
	require.NoError(t, err)

	rootTemplates, err := filepath.Glob(filepath.Join(root, "templates", "*.md.tmpl"))
	require.NoError(t, err)

	for _, file := range append(templates, rootTemplates...) {
		content, err := os.ReadFile(file)
		require.NoError(t, err)

		for i, block := range terraformFence.FindAllStringSubmatch(string(content), -1) {
			snippets[file+"#"+strconv.Itoa(i+1)] = strings.Split(block[1], "\n")
		}
	}

	return snippets
}

// terraformFence captures the body of fenced Terraform code in a documentation template.
var terraformFence = regexp.MustCompile("(?ms)^```(?:terraform|hcl)\n(.*?)^```")

// blockHeader matches a line that opens a block, such as `column {` or `resource "redshift_table" "events" {`.
var blockHeader = regexp.MustCompile(`^\s*[a-z_]+(\s+"[^"]*")*\s*\{\s*$`)

const (
	// importBlockIntroduction makes the modern workflow the first example on every resource page.
	importBlockIntroduction = "Use an `import` block with a JSON identity:"
	// importCLIIntroduction introduces the equivalent CLI command after the block example.
	importCLIIntroduction = "Alternatively, use `terraform import`:"
)

// TestReconciliationSectionDocumentsEveryInput requires each resource template to explain, before its import
// section, how every configurable argument and block reconciles, so a new argument cannot ship without saying whether
// it updates in place or replaces the object.
func TestReconciliationSectionDocumentsEveryInput(t *testing.T) {
	for _, factory := range New("test")().Resources(context.Background()) {
		instance := factory()

		var metadata resource.MetadataResponse
		instance.Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "redshift"}, &metadata)
		t.Run(metadata.TypeName, func(t *testing.T) {
			name := strings.TrimPrefix(metadata.TypeName, "redshift_")
			template, err := os.ReadFile(filepath.Join("..", "..", "templates", "resources", name+".md.tmpl"))
			require.NoError(t, err)
			section := reconciliationSection(t, string(template))
			assert.True(t, changeTableHeader.MatchString(section), "the Reconciliation section needs a | Change | Result | table")

			var response resource.SchemaResponse
			instance.Schema(context.Background(), resource.SchemaRequest{}, &response)

			var missing []string

			for _, input := range documentedInputs(response.Schema) {
				if !strings.Contains(section, "`"+input+"`") {
					missing = append(missing, input)
				}
			}

			assert.Empty(t, missing, "the Reconciliation section must name these inputs in backticks")
		})
	}
}

// changeTableHeader matches the header row of the hand-aligned reconciliation table.
var changeTableHeader = regexp.MustCompile(`(?m)^\| Change +\| Result +\|$`)

// reconciliationSection returns the text between the Reconciliation heading and the Import heading that must
// follow it.
func reconciliationSection(t *testing.T, template string) string {
	t.Helper()

	start := strings.Index(template, "\n## Reconciliation\n")
	require.NotEqual(t, -1, start, "template needs a ## Reconciliation section")
	length := strings.Index(template[start:], "\n## Import\n")
	require.NotEqual(t, -1, length, "## Reconciliation must come before ## Import")

	return template[start : start+length]
}

// documentedInputs lists what a reconciliation table must name: every configurable attribute, and every block
// through its configurable fields as block.field at any depth, or by its own name when it has none, since a row about
// `timeouts.create` already names the timeouts block.
func documentedInputs(s schema.Schema) []string {
	var inputs []string

	for name, attribute := range s.Attributes {
		if attribute.IsRequired() || attribute.IsOptional() {
			inputs = append(inputs, name)
		}
	}

	for name, block := range s.Blocks {
		inputs = append(inputs, blockInputs(name, block)...)
	}

	slices.Sort(inputs)

	return inputs
}

// blockInputs lists the configurable fields of a block as dotted paths, or the block itself when it has none.
func blockInputs(path string, block schema.Block) []string {
	var inputs []string

	for name, child := range nestedInputs(block) {
		switch child := child.(type) {
		case schema.Block:
			inputs = append(inputs, blockInputs(path+"."+name, child)...)
		case schema.Attribute:
			if child.IsRequired() || child.IsOptional() {
				inputs = append(inputs, path+"."+name)
			}
		}
	}

	if len(inputs) == 0 {
		return []string{path}
	}

	return inputs
}

// templateSubcategory returns the documentation category a type's template declares.
func templateSubcategory(t *testing.T, kind, name string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join("..", "..", "templates", kind, name+".md.tmpl"))
	require.NoError(t, err)

	match := regexp.MustCompile(`(?m)^subcategory: (.+)$`).FindStringSubmatch(string(content))
	require.NotNil(t, match, "templates/%s/%s.md.tmpl needs a subcategory", kind, name)

	return strings.TrimSpace(match[1])
}

// TestDataSourcesShareTheirResourceSubcategory documents every lookup and listing next to the resource it observes;
// data sources without a resource use one of the resource categories, so no category holds only data sources.
func TestDataSourcesShareTheirResourceSubcategory(t *testing.T) {
	resources, _ := registeredTypeNames()
	categories := map[string]bool{}

	for _, name := range resources {
		categories[templateSubcategory(t, "resources", strings.TrimPrefix(name, "redshift_"))] = true
	}

	for _, test := range parityCases {
		name := registeredDataSourceName(test.source)
		actual := templateSubcategory(t, "data-sources", name)

		if test.resource != nil {
			assert.Equal(t, templateSubcategory(t, "resources", registeredResourceName(test.resource)), actual, "redshift_%s", name)
		} else {
			assert.True(t, categories[actual], "redshift_%s uses subcategory %q, which no resource uses", name, actual)
		}
	}
}

// providerRequirement matches the documented version constraint of this provider.
var providerRequirement = regexp.MustCompile(`source\s*=\s*"netcheck-de/redshift"\s+version\s*=\s*"([^"]*)"`)

// TestDocumentedProviderVersionsAgree requires one release series in every place that tells users which provider
// version to install, so a release cannot update only some of them.
func TestDocumentedProviderVersionsAgree(t *testing.T) {
	constraints := map[string]string{}

	for _, file := range []string{"README.md", "docs/index.md", "examples/provider/provider.tf", "examples/complete/versions.tf"} {
		text, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(file)))
		require.NoError(t, err)

		match := providerRequirement.FindSubmatch(text)
		require.NotNil(t, match, "%s must require the provider with a version", file)
		assert.Regexp(t, `^~> \d+\.\d+$`, string(match[1]), file)
		constraints[string(match[1])] = file
	}

	assert.Len(t, constraints, 1, "%v", constraints)
}
