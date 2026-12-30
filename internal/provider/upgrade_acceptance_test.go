package provider

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// upgradeBaseline is the published release that TestAccUpgradeFromRelease upgrades from. Move it to the new release
// after publishing, and drop upgradeRetiredNames once the baseline is 0.8 or later.
const upgradeBaseline = "0.7.0"

// upgradeRetiredNames and upgradeCurrentNames fill the @ placeholders of the upgrade configuration.
var (
	upgradeRetiredNames = strings.NewReplacer("@database", "database_name", "@schema", "schema_name", "@datashare", "datashare_name",
		"@policy", "policy_name", "@object", "object_name", "@relation", "object_name", "@table", "object_name",
		"@language", "language_name", "@member_kind", "kind", "@iam_role", "iam_role", "@no_backup", `"NO"`, "@member_relation", "table",
		"@role_recipient", "role = redshift_role.reader.name", "@int_argument", `"int"`)
	upgradeCurrentNames = strings.NewReplacer("@database", "database", "@schema", "schema", "@datashare", "datashare",
		"@policy", "policy", "@object", "object", "@relation", "relation", "@table", "table",
		"@language", "language", "@member_kind", "object_type", "@iam_role", "iam_role_arn", "@no_backup", "false", "@member_relation", "relation",
		"@role_recipient", "grantee = redshift_role.reader.name\n  grantee_type = \"ROLE\"", "@int_argument", `["int"]`)
)

// upgradeConfiguration declares the resources that version 0.8 changed, apart from external models, which need Amazon
// Bedrock access, and datashare grants, which need another namespace. changed applies in-place updates.
func upgradeConfiguration(region, workgroup, database, name string, changed bool) string {
	volatility, text, privileges, label := "VOLATILE", "Before the upgrade.", `["SELECT"]`, 32
	if changed {
		volatility, text, privileges, label = "STABLE", "After the upgrade.", `["SELECT", "INSERT"]`, 64
	}

	secret := ""
	if arn := testAccSecretARN(false); arn != "" {
		secret = fmt.Sprintf("secret_arn = %q", arn)
	}

	return fmt.Sprintf(`
provider "redshift" {
  region         = %[1]q
  workgroup_name = %[2]q
  database       = %[3]q
  %[13]s
}
resource "redshift_database" "local" { name = %[4]q }
resource "redshift_role" "reader" { name = "%[4]s_reader" }
resource "redshift_user" "owner" {
  name              = "%[4]s_owner"
  password_disabled = true
}
resource "redshift_schema" "local" {
  database = redshift_database.local.name
  name     = "serving"
}
resource "redshift_table" "events" {
  database = redshift_schema.local.database
  schema   = redshift_schema.local.name
  name     = "events"
  backup   = @no_backup
  column {
    name = "id"
    type = "BIGINT"
  }
  column {
    name = "label"
    type = "VARCHAR(%[8]d)"
  }
}
resource "redshift_view" "events" {
  database     = redshift_table.events.database
  schema       = redshift_table.events.schema
  name         = "event_ids"
  query        = "SELECT id FROM serving.events"
  late_binding = true
  depends_on   = [redshift_table.events]
}
resource "redshift_comment" "events" {
  @database   = redshift_table.events.database
  @schema     = redshift_table.events.schema
  object_type = "TABLE"
  @object = redshift_table.events.name
  text        = %[6]q
}
resource "redshift_grant" "schema" {
  @database  = redshift_schema.local.database
  @schema    = redshift_schema.local.name
  @role_recipient
  scope      = "SCHEMA"
  privileges = ["USAGE"]
}
resource "redshift_object_grant" "events" {
  @database    = redshift_table.events.database
  @schema      = redshift_table.events.schema
  object_type  = "TABLE"
  @object  = redshift_table.events.name
  grantee      = redshift_role.reader.name
  grantee_type = "ROLE"
  privileges   = %[7]s
}
resource "redshift_column_grant" "events" {
  @database    = redshift_table.events.database
  @schema      = redshift_table.events.schema
  @relation  = redshift_table.events.name
  grantee      = redshift_user.owner.name
  grantee_type = "USER"
  privileges   = { SELECT = ["id"] }
}
resource "redshift_default_privilege" "tables" {
  @database    = redshift_schema.local.database
  @schema      = redshift_schema.local.name
  owner        = redshift_user.owner.name
  object_type  = "TABLES"
  grantee      = redshift_role.reader.name
  grantee_type = "ROLE"
  privileges   = %[7]s
}
resource "redshift_language_grant" "plpgsql" {
  @database     = redshift_database.local.name
  @language = "plpgsql"
  grantee       = redshift_role.reader.name
  grantee_type  = "ROLE"
  privileges    = ["USAGE"]
}
resource "redshift_masking_policy" "label" {
  database   = redshift_database.local.name
  name       = "%[4]s_label"
  expression = "'***'::VARCHAR(32)"
  input_column {
    name = "label"
    type = "VARCHAR(32)"
  }
}
resource "redshift_policy_grant" "events" {
  @database   = redshift_table.events.database
  @schema     = redshift_table.events.schema
  @table = redshift_table.events.name
  policy_type = "MASKING"
  @policy     = redshift_masking_policy.label.name
  privileges  = ["SELECT"]
}
resource "redshift_datashare" "producer" {
  database = redshift_database.local.name
  name     = "%[4]s_share"
}
resource "redshift_schema" "shared" {
  database = redshift_database.local.name
  name     = "shared"
}
resource "redshift_table" "shared" {
  database = redshift_schema.shared.database
  schema   = redshift_schema.shared.name
  name     = "shared"
  column {
    name = "id"
    type = "INTEGER"
  }
}
resource "redshift_datashare_schema" "producer" {
  database    = redshift_datashare.producer.database
  datashare   = redshift_datashare.producer.name
  schema      = redshift_schema.shared.name
  include_new = false
}
resource "redshift_datashare_membership" "tables" {
  database     = redshift_datashare_schema.producer.database
  datashare    = redshift_datashare_schema.producer.datashare
  schema       = redshift_datashare_schema.producer.schema
  @member_kind = "TABLES"
  all          = true
  depends_on   = [redshift_table.shared]
}
resource "redshift_datashare" "single" {
  database = redshift_database.local.name
  name     = "%[4]s_single"
}
resource "redshift_datashare_schema" "single" {
  database    = redshift_datashare.single.database
  datashare   = redshift_datashare.single.name
  schema      = redshift_schema.shared.name
  include_new = false
}
resource "redshift_datashare_table" "single" {
  database         = redshift_datashare_schema.single.database
  datashare        = redshift_datashare_schema.single.datashare
  schema           = redshift_datashare_schema.single.schema
  @member_relation = redshift_table.shared.name
}
resource "redshift_function" "double" {
  database    = redshift_schema.local.database
  schema      = redshift_schema.local.name
  name        = "f_double"
  arguments   = ["int"]
  return_type = "int"
  body        = "SELECT $1 * 2"
}
resource "redshift_object_grant" "double" {
  @database    = redshift_function.double.database
  @schema      = redshift_function.double.schema
  object_type  = "FUNCTION"
  @object      = redshift_function.double.name
  arguments    = @int_argument
  grantee      = redshift_role.reader.name
  grantee_type = "ROLE"
  privileges   = ["EXECUTE"]
}
# Leaves backup out, which the upgrade must not turn into a replacement.
resource "redshift_materialized_view" "copied" {
  database = redshift_table.copied.database
  schema   = redshift_table.copied.schema
  name     = "copied_ids"
  query    = "SELECT id FROM serving.copied"
  depends_on = [redshift_table.copied]
}
resource "redshift_datashare_privilege" "producer" {
  @database    = redshift_datashare.producer.database
  @datashare   = redshift_datashare.producer.name
  grantee      = redshift_role.reader.name
  grantee_type = "ROLE"
  privileges   = ["SHARE"]
}
resource "redshift_external_function" "upper" {
  database        = redshift_schema.local.database
  schema          = redshift_schema.local.name
  name            = "f_upper"
  arguments       = ["VARCHAR"]
  return_type     = "VARCHAR"
  volatility      = %[5]q
  lambda_function = %[9]q
  @iam_role       = %[10]q
}
resource "redshift_copy_job" "events" {
  database = redshift_table.copied.database
  name     = "%[4]s_copy"
  source   = "%[11]s/%[4]s/"
  @iam_role = %[12]q
  auto     = false
  table {
    schema = redshift_table.copied.schema
    name   = redshift_table.copied.name
  }
}
resource "redshift_table" "copied" {
  database = redshift_schema.local.database
  schema   = redshift_schema.local.name
  name     = "copied"
  column {
    name = "id"
    type = "INTEGER"
  }
}
`, region, workgroup, database, name, volatility, text, privileges, label,
		os.Getenv("REDSHIFT_ACC_LAMBDA_FUNCTION"), os.Getenv("REDSHIFT_ACC_LAMBDA_ROLE"),
		strings.TrimRight(os.Getenv("REDSHIFT_ACC_COPY_SOURCE"), "/"), os.Getenv("REDSHIFT_ACC_COPY_ROLE"), secret)
}

// upgradeRelease selects a published provider from the Terraform Registry.
func upgradeRelease(version string) map[string]resource.ExternalProvider {
	return map[string]resource.ExternalProvider{"redshift": {Source: providerSourceAddress, VersionConstraint: "= " + version}}
}

// TestAccUpgradeFromRelease applies a configuration with the published baseline, switches to this provider with the
// current argument names, and requires that nothing changes before it updates resources in place. The published binary
// does not share the test process's warehouse write gate, so the test never runs in parallel; t.Setenv enforces that.
func TestAccUpgradeFromRelease(t *testing.T) {
	region, workgroup, database := testAccWorkgroup(t, "REDSHIFT_ACC_LAMBDA_FUNCTION", "REDSHIFT_ACC_LAMBDA_ROLE", "REDSHIFT_ACC_COPY_SOURCE", "REDSHIFT_ACC_COPY_ROLE")
	// State names the published provider's address, so the development provider must answer to the same one.
	t.Setenv(resource.EnvTfAccProviderNamespace, "netcheck-de")

	name := "acc_upgrade_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	current := map[string]func() (tfprotov6.ProviderServer, error){"redshift": testAccProviderServer}

	var updates []plancheck.PlanCheck
	for _, address := range []string{"redshift_table.events", "redshift_comment.events", "redshift_object_grant.events", "redshift_default_privilege.tables", "redshift_external_function.upper"} {
		updates = append(updates, plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate))
	}

	for _, address := range []string{
		"redshift_database.local", "redshift_schema.local", "redshift_role.reader", "redshift_user.owner", "redshift_view.events", "redshift_grant.schema",
		"redshift_column_grant.events", "redshift_language_grant.plpgsql", "redshift_policy_grant.events", "redshift_datashare_privilege.producer", "redshift_copy_job.events",
		"redshift_datashare.producer", "redshift_datashare_membership.tables", "redshift_datashare_table.single", "redshift_function.double", "redshift_object_grant.double", "redshift_materialized_view.copied",
	} {
		updates = append(updates, plancheck.ExpectResourceAction(address, plancheck.ResourceActionNoop))
	}

	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{ExternalProviders: upgradeRelease(upgradeBaseline), Config: upgradeRetiredNames.Replace(upgradeConfiguration(region, workgroup, database, name, false))},
			{
				ProtoV6ProviderFactories: current, Config: upgradeCurrentNames.Replace(upgradeConfiguration(region, workgroup, database, name, false)),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				ProtoV6ProviderFactories: current, Config: upgradeCurrentNames.Replace(upgradeConfiguration(region, workgroup, database, name, true)),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: updates},
			},
		},
	})
}
