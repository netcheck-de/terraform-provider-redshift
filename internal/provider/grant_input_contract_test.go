package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	testresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/assert"
)

// TestContractGrantRejectsWideningInput runs Terraform with input that would silently grant more, or revoke, than
// written: an empty schema, also when it is known only during apply, a null privilege, and an import that names the
// schema by a retired key.
func TestContractGrantRejectsWideningInput(t *testing.T) {
	t.Parallel()

	configuration := func(schema, privileges string) string {
		return fmt.Sprintf(`
provider "redshift" {
  region         = "eu-central-1"
  workgroup_name = "warehouse"
  database       = "admin"
}
resource "terraform_data" "empty" { input = "x" }
resource "redshift_grant" "readers" {
  database     = "analytics"
  schema       = %s
  grantee      = "example:readers"
  grantee_type = "ROLE"
  scope        = "TABLES"
  privileges   = %s
}`, schema, privileges)
	}

	for name, step := range map[string]testresource.TestStep{
		"empty schema":            {Config: configuration(`""`, `["SELECT"]`), ExpectError: regexp.MustCompile("schema must not be empty")},
		"schema empty in apply":   {Config: configuration(`trimprefix(terraform_data.empty.output, "x")`, `["SELECT"]`), ExpectError: regexp.MustCompile("schema must not be empty")},
		"null privilege":          {Config: configuration(`"serving"`, `["SELECT", null]`), ExpectError: regexp.MustCompile("(?i)null")},
		"import with retired key": {Config: configuration(`"serving"`, `["SELECT"]`), ResourceName: "redshift_grant.readers", ImportState: true, ImportStateId: `{"database":"analytics","schema_name":"serving","grantee":"example:readers","grantee_type":"ROLE","scope":"TABLES"}`, ExpectError: regexp.MustCompile("Unknown fields: schema_name")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			c := fullCatalog()
			testresource.UnitTest(t, testresource.TestCase{
				ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){"redshift": providerserver.NewProtocol6WithError(&redshiftProvider{version: "test", client: c})},
				Steps:                    []testresource.TestStep{step},
			})
			assert.Empty(t, c.writes)
		})
	}
}
