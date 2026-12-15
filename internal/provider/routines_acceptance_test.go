package provider

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/redshiftdata"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	dataapi "github.com/netcheck-de/terraform-provider-redshift/internal/redshiftdata"
	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
	"github.com/stretchr/testify/require"
)

// TestAccRoutinesLifecycle verifies function and procedure creation, overload lookups and listings, in-place
// redefinition, drift repair, import followed by an in-place plan, and restrictive deletion in an isolated database.
func TestAccRoutinesLifecycle(t *testing.T) {
	t.Parallel()

	region, workgroup, database := testAccWorkgroup(t)
	name := "acc_routines_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	configuration := func(functionBody, volatility, security string) string {
		return fmt.Sprintf(`
provider "redshift" {
  region = %q
  workgroup_name = %q
  database = %q
}
resource "redshift_database" "local" { name = %q }
resource "redshift_schema" "local" {
  database = redshift_database.local.name
  name = "serving"
}
resource "redshift_function" "label" {
  database = redshift_schema.local.database
  schema = redshift_schema.local.name
  name = "f_acc_label"
  arguments = ["int", "varchar(32)"]
  return_type = "varchar(64)"
  volatility = %q
  body = %q
}
resource "redshift_function" "label_overload" {
  database = redshift_schema.local.database
  schema = redshift_schema.local.name
  name = "f_acc_label"
  arguments = ["int"]
  return_type = "varchar"
  body = "SELECT $1::varchar"
}
data "redshift_function" "label" {
  database = redshift_function.label.database
  schema = redshift_function.label.schema
  name = redshift_function.label.name
  arguments = ["integer", "character varying"]
}
resource "redshift_procedure" "scale" {
  database = redshift_schema.local.database
  schema = redshift_schema.local.name
  name = "sp_acc_scale"
  argument {
    name = "factor"
    type = "integer"
  }
  argument {
    name = "amount"
    mode = "INOUT"
    type = "bigint"
  }
  argument {
    name = "label"
    mode = "OUT"
    type = "varchar(64)"
  }
  security = %q
  body = <<-SQL
    BEGIN
      amount := amount * factor;
      label := 'scaled';
    END;
  SQL
}
resource "redshift_procedure" "nonatomic" {
  database = redshift_schema.local.database
  schema = redshift_schema.local.name
  name = "sp_acc_nonatomic"
  nonatomic = true
  body = "BEGIN NULL; END;"
}
data "redshift_procedure" "scale" {
  database = redshift_procedure.scale.database
  schema = redshift_procedure.scale.schema
  name = redshift_procedure.scale.name
  arguments = [for argument in redshift_procedure.scale.argument : argument.type if argument.mode != "OUT"]
}
data "redshift_functions" "label" {
  database = redshift_schema.local.database
  schema = redshift_schema.local.name
  name = "f_acc_label"
  depends_on = [redshift_function.label, redshift_function.label_overload]
}
data "redshift_procedures" "schema" {
  database = redshift_schema.local.database
  schema = redshift_schema.local.name
  depends_on = [redshift_procedure.scale, redshift_procedure.nonatomic]
}
data "redshift_procedures" "scale" {
  database = redshift_procedure.scale.database
  schema = redshift_procedure.scale.schema
  name = redshift_procedure.scale.name
}
provider "redshiftroutines" {
  region = %q
  workgroup_name = %q
  database = %q
}
data "redshift_routine_parameters" "default" {
  provider = redshiftroutines
  schema = "serving"
  routine_name = "sp_acc_scale"
  routine_type = "PROCEDURE"
  depends_on = [redshift_procedure.scale]
}
data "redshift_routine_parameters" "explicit" {
  database = redshift_procedure.scale.database
  schema = "serving"
  routine_name = "sp_acc_scale"
  routine_type = "PROCEDURE"
}
data "redshift_routine_parameters" "functions" {
  database = redshift_schema.local.database
  schema = "serving"
  routine_name = "f_acc_label"
  routine_type = "FUNCTION"
  depends_on = [redshift_function.label, redshift_function.label_overload]
}
`, region, workgroup, database, name, volatility, functionBody, security, region, workgroup, name)
	}
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(region))
	require.NoError(t, err)

	client := testAccDataClient(&dataapi.Client{API: redshiftdata.NewFromConfig(cfg), Workgroup: workgroup, Timeout: 5 * time.Minute, Poll: time.Second})
	admin, target := sqlclient.Connection{Database: database}, sqlclient.Connection{Database: name}

	t.Cleanup(func() {
		rows, err := client.Query(ctx, admin, "SELECT database_name FROM svv_redshift_databases WHERE database_name = :name", map[string]string{"name": name})
		require.NoError(t, err)

		if len(rows) != 0 {
			_, err = client.Query(ctx, admin, sqlclient.Stmt("DROP DATABASE").Ident(name).String(), nil)
			require.NoError(t, err)
		}
	})
	// The forgotten routines are no longer in state, so their import IDs are recorded when they are created.
	ids := map[string]string{}
	recordIDs := func(state *terraform.State) error {
		for _, address := range []string{"redshift_function.label", "redshift_procedure.scale"} {
			ids[address] = state.RootModule().Resources[address].Primary.ID
		}

		return nil
	}
	recordedID := func(address string) resource.ImportStateIdFunc {
		return func(*terraform.State) (string, error) { return ids[address], nil }
	}

	nestedCommentBody := "SELECT /* outer /* inner */ ' */ 'a b'"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProviderFactories("redshift", "redshiftroutines"),
		Steps: []resource.TestStep{
			{Config: configuration("SELECT $2 || '-' || $1::varchar", "IMMUTABLE", "INVOKER"), Check: resource.ComposeAggregateTestCheckFunc(
				recordIDs,
				resource.TestCheckResourceAttr("redshift_function.label", "signature", "INTEGER, CHARACTER VARYING"),
				resource.TestCheckResourceAttr("data.redshift_function.label", "return_type", "CHARACTER VARYING"),
				resource.TestCheckResourceAttr("redshift_procedure.scale", "signature", "INTEGER, BIGINT"),
				resource.TestCheckResourceAttr("data.redshift_procedure.scale", "security", "INVOKER"),
				resource.TestCheckResourceAttr("data.redshift_procedure.scale", "argument.#", "3"),
				resource.TestCheckResourceAttr("data.redshift_procedure.scale", "argument.2.mode", "OUT"),
				resource.TestCheckResourceAttr("data.redshift_procedure.scale", "argument.2.type", "CHARACTER VARYING"),
				// Listings are ordered by schema, name, and argument types.
				resource.TestCheckResourceAttr("data.redshift_functions.label", "functions.#", "2"),
				resource.TestCheckResourceAttr("data.redshift_functions.label", "functions.0.signature", "INTEGER"),
				resource.TestCheckResourceAttr("data.redshift_functions.label", "functions.1.signature", "INTEGER, CHARACTER VARYING"),
				resource.TestCheckResourceAttr("data.redshift_functions.label", "functions.1.arguments.1", "CHARACTER VARYING"),
				resource.TestCheckResourceAttr("data.redshift_functions.label", "functions.1.return_type", "CHARACTER VARYING"),
				resource.TestCheckResourceAttr("data.redshift_functions.label", "functions.1.volatility", "IMMUTABLE"),
				resource.TestCheckResourceAttr("data.redshift_functions.label", "functions.1.language", "SQL"),
				resource.TestCheckResourceAttrPair("data.redshift_functions.label", "functions.1.owner", "redshift_function.label", "owner"),
				resource.TestCheckResourceAttr("data.redshift_procedures.schema", "procedures.#", "2"),
				resource.TestCheckResourceAttr("data.redshift_procedures.schema", "procedures.0.name", "sp_acc_nonatomic"),
				resource.TestCheckResourceAttr("data.redshift_procedures.schema", "procedures.1.name", "sp_acc_scale"),
				resource.TestCheckResourceAttr("data.redshift_procedures.scale", "procedures.#", "1"),
				resource.TestCheckResourceAttr("data.redshift_procedures.scale", "procedures.0.database", name),
				resource.TestCheckResourceAttr("data.redshift_procedures.scale", "procedures.0.schema", "serving"),
				resource.TestCheckResourceAttr("data.redshift_procedures.scale", "procedures.0.name", "sp_acc_scale"),
				resource.TestCheckResourceAttr("data.redshift_procedures.scale", "procedures.0.signature", "INTEGER, BIGINT"),
				resource.TestCheckResourceAttr("data.redshift_procedures.schema", "procedures.0.signature", ""),
				resource.TestCheckResourceAttr("data.redshift_procedures.schema", "procedures.1.signature", "INTEGER, BIGINT"),
				resource.TestCheckResourceAttr("data.redshift_procedures.scale", "procedures.0.security", "INVOKER"),
				resource.TestCheckResourceAttr("data.redshift_routine_parameters.default", "routine_parameters.#", "3"),
				resource.TestCheckTypeSetElemNestedAttrs("data.redshift_routine_parameters.default", "routine_parameters.*", map[string]string{
					"parameter_name": "amount", "mode": "INOUT", "data_type": "BIGINT", "database": name,
				}),
				resource.TestCheckTypeSetElemNestedAttrs("data.redshift_routine_parameters.explicit", "routine_parameters.*", map[string]string{
					"parameter_name": "label", "mode": "OUT", "data_type": "CHARACTER VARYING", "database": name,
				}),
				resource.TestCheckResourceAttr("data.redshift_routine_parameters.default", "id", fmt.Sprintf(`{"database":%q,"routine_name":"sp_acc_scale","routine_type":"PROCEDURE","schema":"serving"}`, name)),
				resource.TestCheckResourceAttrPair("data.redshift_routine_parameters.explicit", "id", "data.redshift_routine_parameters.default", "id"),
				resource.TestCheckResourceAttr("data.redshift_routine_parameters.functions", "routine_parameters.#", "5"),
				resource.TestCheckTypeSetElemNestedAttrs("data.redshift_routine_parameters.functions", "routine_parameters.*", map[string]string{
					"mode": "RETURN", "data_type": "CHARACTER VARYING", "ordinal_position": "0",
				}),
			)},
			// Imports report canonical catalog spellings and the catalog body, and cannot observe nonatomic or SET.
			{ResourceName: "redshift_function.label", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"arguments", "return_type", "body"}},
			{ResourceName: "redshift_procedure.scale", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"argument", "body", "nonatomic", "configuration"}},
			// Imported state holds types without their modifiers; planning the original configuration against it must
			// update in place rather than replace a routine that grants or views may depend on. Terraform imports only
			// into a free address, so the routines are first forgotten without being dropped.
			{Config: forgetRoutines(configuration("SELECT $2 || '-' || $1::varchar", "IMMUTABLE", "INVOKER"))},
			{Config: configuration("SELECT $2 || '-' || $1::varchar", "IMMUTABLE", "INVOKER"), ResourceName: "redshift_function.label", ImportState: true, ImportStatePersist: true, ImportStateIdFunc: recordedID("redshift_function.label")},
			{Config: configuration("SELECT $2 || '-' || $1::varchar", "IMMUTABLE", "INVOKER"), ResourceName: "redshift_procedure.scale", ImportState: true, ImportStatePersist: true, ImportStateIdFunc: recordedID("redshift_procedure.scale")},
			{Config: configuration("SELECT $2 || '-' || $1::varchar", "IMMUTABLE", "INVOKER"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction("redshift_function.label", plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction("redshift_procedure.scale", plancheck.ResourceActionUpdate),
			}}},
			{Config: configuration("SELECT $1::varchar || ':' || $2", "STABLE", "DEFINER"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("redshift_function.label", "volatility", "STABLE"),
				resource.TestCheckResourceAttr("redshift_procedure.scale", "security", "DEFINER"),
				resource.TestCheckResourceAttr("data.redshift_procedures.scale", "procedures.0.security", "DEFINER"),
				resource.TestCheckResourceAttr("data.redshift_procedures.schema", "procedures.1.security", "DEFINER"),
			)},
			{Config: configuration("SELECT $1::varchar || ':' || $2", "STABLE", "DEFINER"), PlanOnly: true, ExpectNonEmptyPlan: true, PreConfig: func() {
				_, err := client.Query(ctx, target, `CREATE OR REPLACE FUNCTION serving.f_acc_label(integer, varchar) RETURNS varchar STABLE AS $$ SELECT 'drift' $$ LANGUAGE sql`, nil)
				require.NoError(t, err)
			}},
			{Config: configuration("SELECT $1::varchar || ':' || $2", "STABLE", "DEFINER")},
			{Config: configuration(nestedCommentBody, "STABLE", "DEFINER")},
			{
				Config: configuration(nestedCommentBody, "STABLE", "DEFINER"), PlanOnly: true, ExpectNonEmptyPlan: true,
				PreConfig: func() {
					_, err := client.Query(ctx, target, `CREATE OR REPLACE FUNCTION serving.f_acc_label(integer, varchar) RETURNS varchar STABLE AS $$ SELECT /* outer /* inner */ ' */ 'a  b' $$ LANGUAGE sql`, nil)
					require.NoError(t, err)
				},
				// PlanOnly steps skip the pre-apply plan, so the check runs on the post-refresh plan.
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("redshift_function.label", plancheck.ResourceActionUpdate),
				}},
			},
			{Config: configuration(nestedCommentBody, "STABLE", "DEFINER"), Check: func(*terraform.State) error {
				rows, err := client.Query(ctx, target, `SELECT serving.f_acc_label(1, 'input') AS label`, nil)
				require.NoError(t, err)
				require.Equal(t, []sqlclient.Row{{"label": "a b"}}, rows)

				return nil
			}},
		},
	})
}

// forgetRoutines replaces the routines the import steps re-import, and the lookups reading them, with removed blocks
// that keep the objects, so the next steps can import them into free addresses.
func forgetRoutines(configuration string) string {
	forgotten := map[string]bool{
		`resource "redshift_function" "label" {`: true, `resource "redshift_procedure" "scale" {`: true,
		`data "redshift_function" "label" {`: true, `data "redshift_procedure" "scale" {`: true,
		`data "redshift_procedures" "schema" {`: true, `data "redshift_procedures" "scale" {`: true,
		`data "redshift_functions" "label" {`:            true,
		`data "redshift_routine_parameters" "default" {`: true, `data "redshift_routine_parameters" "explicit" {`: true,
		`data "redshift_routine_parameters" "functions" {`: true,
	}

	var kept []string

	skipping := false

	for line := range strings.SplitSeq(configuration, "\n") {
		switch {
		case forgotten[line]:
			skipping = true
		case skipping && line == "}":
			skipping = false
		case !skipping:
			kept = append(kept, line)
		}
	}

	return strings.Join(kept, "\n") + `
removed {
  from = redshift_function.label
  lifecycle { destroy = false }
}
removed {
  from = redshift_procedure.scale
  lifecycle { destroy = false }
}
`
}
