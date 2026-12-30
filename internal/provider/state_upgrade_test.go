package provider

import (
	"context"
	"encoding/json"
	"maps"
	"math/big"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stateUpgradeCase is version 0 state, as version 0.7 recorded it, and the attributes the upgrade must produce.
type stateUpgradeCase struct {
	prior    string
	expected map[string]string
}

// stateUpgradeCases covers every resource whose attributes were renamed, retyped, or given a default in version 0.8.
var stateUpgradeCases = map[string]stateUpgradeCase{
	"redshift_column_grant": {
		`{"id":"{\"database_name\":\"sales\",\"grantee\":\"readers\",\"grantee_type\":\"ROLE\",\"object_name\":\"orders\",\"schema_name\":\"serving\"}",
			"database_name":"sales","schema_name":"serving","object_name":"orders","grantee":"readers","grantee_type":"ROLE","privileges":{"SELECT":["id"]}}`,
		map[string]string{"id": `{"database":"sales","grantee":"readers","grantee_type":"ROLE","relation":"orders","schema":"serving"}`, "database": "sales", "schema": "serving", "relation": "orders"},
	},
	"redshift_comment": {
		`{"id":"{\"database_name\":\"sales\",\"object_name\":\"sales\",\"object_type\":\"DATABASE\"}","database_name":"sales","schema_name":null,"object_name":"sales","object_type":"DATABASE","text":"Sales."}`,
		map[string]string{"id": `{"database":"sales","object":"sales","object_type":"DATABASE"}`, "database": "sales", "object": "sales", "text": "Sales."},
	},
	"redshift_datashare_privilege": {
		`{"id":"{\"database_name\":\"sales\",\"datashare_name\":\"orders\",\"grantee\":\"etl\",\"grantee_type\":\"USER\"}","database_name":"sales","datashare_name":"orders","grantee":"etl","grantee_type":"USER","privileges":["SHARE"]}`,
		map[string]string{"id": `{"database":"sales","datashare":"orders","grantee":"etl","grantee_type":"USER"}`, "database": "sales", "datashare": "orders"},
	},
	"redshift_default_privilege": {
		`{"id":"{\"database_name\":\"sales\",\"owner\":\"etl\",\"schema_name\":\"serving\"}","database_name":"sales","schema_name":"serving","owner":"etl","object_type":"TABLES","grantee":"readers","grantee_type":"ROLE","privileges":["SELECT"]}`,
		map[string]string{"id": `{"database":"sales","owner":"etl","schema":"serving"}`, "database": "sales", "schema": "serving"},
	},
	"redshift_grant": {
		`{"id":"{\"database_name\":\"sales\",\"role\":\"readers\",\"schema_name\":\"serving\",\"scope\":\"SCHEMA\"}","database_name":"sales","schema_name":"serving","role":"readers","scope":"SCHEMA","privileges":["USAGE"]}`,
		map[string]string{"id": `{"database":"sales","grantee":"readers","grantee_type":"ROLE","schema":"serving","scope":"SCHEMA"}`, "database": "sales", "schema": "serving", "grantee": "readers", "grantee_type": "ROLE"},
	},
	"redshift_language_grant": {
		`{"id":"{\"database_name\":\"sales\",\"language_name\":\"SQL\"}","database_name":"sales","language_name":"SQL","grantee":"readers","grantee_type":"ROLE","privileges":["USAGE"]}`,
		map[string]string{"id": `{"database":"sales","language":"SQL"}`, "database": "sales", "language": "SQL"},
	},
	"redshift_object_grant": {
		`{"id":"{\"arguments\":\"NUMERIC, INTEGER\",\"database_name\":\"sales\",\"grantee\":\"readers\",\"grantee_type\":\"ROLE\",\"object_name\":\"f\",\"object_type\":\"FUNCTION\",\"schema_name\":\"serving\"}",
			"database_name":"sales","schema_name":"serving","object_name":"f","arguments":"numeric(10,2), int","object_type":"FUNCTION","grantee":"readers","grantee_type":"ROLE","privileges":["EXECUTE"]}`,
		map[string]string{"id": `{"arguments":"NUMERIC, INTEGER","database":"sales","grantee":"readers","grantee_type":"ROLE","object":"f","object_type":"FUNCTION","schema":"serving"}`, "database": "sales", "schema": "serving", "object": "f", "arguments": "numeric(10,2)|int"},
	},
	"redshift_policy_grant": {
		`{"id":"{\"database_name\":\"sales\",\"policy_name\":\"region\",\"schema_name\":\"serving\"}","database_name":"sales","schema_name":"serving","object_name":"regions","policy_type":"RLS","policy_name":"region","privileges":["SELECT"]}`,
		map[string]string{"id": `{"database":"sales","policy":"region","schema":"serving"}`, "database": "sales", "schema": "serving", "policy": "region", "table": "regions"},
	},
	"redshift_database": {
		`{"id":"{\"name\":\"consumer\"}","name":"consumer","share_name":"orders","database_type":"shared"}`,
		map[string]string{"id": `{"name":"consumer"}`, "name": "consumer", "datashare": "orders"},
	},
	"redshift_datashare": {
		`{"id":"{\"database\":\"sales\",\"name\":\"orders\"}","database":"sales","name":"orders","share_id":100,"owner":"etl"}`,
		map[string]string{"id": `{"database":"sales","name":"orders"}`, "owner": "etl", "datashare_id": "100"},
	},
	"redshift_datashare_grant": {
		`{"id":"{\"account_id\":\"123456789012\",\"database\":\"sales\",\"datashare\":\"orders\"}","database":"sales","datashare":"orders","account_id":"123456789012","namespace_id":null}`,
		map[string]string{"id": `{"consumer_account":"123456789012","database":"sales","datashare":"orders"}`, "consumer_account": "123456789012", "consumer_namespace": ""},
	},
	"redshift_datashare_table": {
		`{"id":"{\"database\":\"sales\",\"datashare\":\"orders\",\"schema\":\"serving\",\"table\":\"events\"}","database":"sales","datashare":"orders","schema":"serving","table":"events"}`,
		map[string]string{"id": `{"database":"sales","datashare":"orders","relation":"events","schema":"serving"}`, "schema": "serving", "relation": "events"},
	},
	"redshift_datashare_membership": {
		`{"id":"{\"database\":\"sales\",\"datashare\":\"orders\",\"kind\":\"TABLES\",\"schema\":\"serving\"}","database":"sales","datashare":"orders","schema":"serving","kind":"TABLES","all":true}`,
		map[string]string{"id": `{"database":"sales","datashare":"orders","object_type":"TABLES","schema":"serving"}`, "object_type": "TABLES", "all": "true"},
	},
	"redshift_materialized_view": {
		`{"id":"{\"database\":\"sales\",\"name\":\"mv\",\"schema\":\"serving\"}","database":"sales","schema":"serving","name":"mv","query":"SELECT 1","backup":null}`,
		map[string]string{"id": `{"database":"sales","name":"mv","schema":"serving"}`, "query": "SELECT 1", "backup": "true"},
	},
	"redshift_copy_job": {
		`{"id":"{\"database\":\"sales\",\"name\":\"load\"}","database":"sales","name":"load","iam_role":"arn:aws:iam::123456789012:role/loader","source":"s3://example/"}`,
		map[string]string{"id": `{"database":"sales","name":"load"}`, "database": "sales", "iam_role_arn": "arn:aws:iam::123456789012:role/loader"},
	},
	"redshift_external_function": {
		`{"id":"{\"arguments\":\"integer\",\"database\":\"sales\",\"name\":\"f\",\"schema\":\"serving\"}","database":"sales","schema":"serving","name":"f","iam_role":"DEFAULT"}`,
		map[string]string{"id": `{"arguments":"integer","database":"sales","name":"f","schema":"serving"}`, "schema": "serving", "iam_role_arn": "DEFAULT"},
	},
	"redshift_external_model": {
		`{"id":"{\"database\":\"sales\",\"name\":\"m\",\"schema\":\"serving\"}","database":"sales","schema":"serving","name":"m","iam_role":"DEFAULT"}`,
		map[string]string{"id": `{"database":"sales","name":"m","schema":"serving"}`, "schema": "serving", "iam_role_arn": "DEFAULT"},
	},
	"redshift_table": {
		`{"id":"{\"database\":\"sales\",\"name\":\"orders\",\"schema\":\"serving\"}","database":"sales","schema":"serving","name":"orders","backup":"NO","column":[{"name":"id","type":"BIGINT"}]}`,
		map[string]string{"id": `{"database":"sales","name":"orders","schema":"serving"}`, "schema": "serving", "backup": "false"},
	},
}

// upgradedState upgrades version 0 state as Terraform does, through the provider server.
func upgradedState(t *testing.T, factory func() resource.Resource, typeName, prior string) map[string]string {
	t.Helper()

	ctx := context.Background()
	server := providerserver.NewProtocol6(&redshiftProvider{version: "test"})()
	_, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	require.NoError(t, err)
	resp, err := server.UpgradeResourceState(ctx, &tfprotov6.UpgradeResourceStateRequest{
		TypeName: typeName, Version: 0, RawState: &tfprotov6.RawState{JSON: []byte(prior)},
	})
	require.NoError(t, err)

	for _, diagnostic := range resp.Diagnostics {
		require.Fail(t, diagnostic.Summary, diagnostic.Detail)
	}

	value, err := resp.UpgradedState.Unmarshal(emptyState(t, factory()).Raw.Type())
	require.NoError(t, err)

	var attributes map[string]tftypes.Value
	require.NoError(t, value.As(&attributes))

	result := map[string]string{}

	for name, attribute := range attributes {
		var (
			text string
			flag bool
		)

		switch {
		case attribute.IsNull():
		case attribute.Type().Is(tftypes.String):
			require.NoError(t, attribute.As(&text))
			result[name] = text
		case attribute.Type().Is(tftypes.Bool):
			require.NoError(t, attribute.As(&flag))
			result[name] = map[bool]string{true: "true", false: "false"}[flag]
		case attribute.Type().Is(tftypes.Number):
			var number big.Float
			require.NoError(t, attribute.As(&number))
			result[name] = number.Text('f', -1)
		case attribute.Type().Is(tftypes.List{ElementType: tftypes.String}) && name == "arguments":
			var elements []tftypes.Value
			require.NoError(t, attribute.As(&elements))

			names := make([]string, len(elements))
			for i, element := range elements {
				require.NoError(t, element.As(&names[i]))
			}

			result[name] = strings.Join(names, "|")
		}
	}

	return result
}

// TestStateUpgradeRenamesAttributes upgrades version 0 state of every resource that changed in version 0.8, also with the
// IDs that named the warehouse before version 0.5.
func TestStateUpgradeRenamesAttributes(t *testing.T) {
	factories := map[string]func() resource.Resource{}

	for _, factory := range registeredResources() {
		var response resource.SchemaResponse
		factory().Schema(context.Background(), resource.SchemaRequest{}, &response)

		typeName := "redshift_" + registeredResourceName(factory)
		factories[typeName] = factory

		assert.EqualValues(t, stateVersion, response.Schema.Version, typeName)
	}

	for typeName, test := range stateUpgradeCases {
		t.Run(typeName, func(t *testing.T) {
			require.Contains(t, factories, typeName)

			var prior map[string]any
			require.NoError(t, json.Unmarshal([]byte(test.prior), &prior))

			for _, field := range append([]string{""}, warehouseIdentityFields...) {
				attributes := maps.Clone(prior)
				if field != "" {
					attributes["id"] = legacyIdentity(t, prior["id"].(string), field)
				}

				encoded, err := json.Marshal(attributes)
				require.NoError(t, err)

				upgraded := upgradedState(t, factories[typeName], typeName, string(encoded))
				for name, value := range test.expected {
					assert.Equal(t, value, upgraded[name], "%s %s", name, field)
				}
			}
		})
	}
}

// TestStateUpgradeRejectsInvalidState reports state that cannot be upgraded instead of dropping it.
func TestStateUpgradeRejectsInvalidState(t *testing.T) {
	target := emptyState(t, newTableResource()).Raw.Type()

	for name, test := range map[string]struct {
		raw *tfprotov6.RawState
		err string
	}{
		"missing":        {nil, "not JSON"},
		"malformed":      {&tfprotov6.RawState{JSON: []byte(`[]`)}, "decode the prior state"},
		"malformed ID":   {&tfprotov6.RawState{JSON: []byte(`{"id":"orders"}`)}, `decode the recorded ID "orders"`},
		"invalid ID":     {&tfprotov6.RawState{JSON: []byte(`{"id":1}`)}, "decode the recorded ID"},
		"unknown backup": {&tfprotov6.RawState{JSON: []byte(`{"backup":"MAYBE"}`)}, "not YES or NO"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := convertState(test.raw, target, renamedAttributes, tableUpgradeBackup)
			require.ErrorContains(t, err, test.err)
		})
	}
}

// TestTableStateUpgradeKeepsUnrecordedBackup leaves the backup of an imported table unrecorded.
func TestTableStateUpgradeKeepsUnrecordedBackup(t *testing.T) {
	for prior, expected := range map[string]string{`"YES"`: "true", `"NO"`: "false", "null": ""} {
		upgraded := upgradedState(t, newTableResource, "redshift_table", `{"database":"sales","schema":"serving","name":"orders","backup":`+prior+`}`)
		assert.Equal(t, expected, upgraded["backup"], prior)
	}
}

// TestMaterializedViewStateUpgradeKeepsRecordedBackup changes only an omitted backup of a view Terraform created: the new
// default must neither override a recorded value nor hide that an imported view was never adopted.
func TestMaterializedViewStateUpgradeKeepsRecordedBackup(t *testing.T) {
	for prior, expected := range map[string]string{
		`"query":"SELECT 1","backup":null`:  "true",
		`"query":"SELECT 1"`:                "true",
		`"query":"SELECT 1","backup":false`: "false",
		`"query":null,"backup":null`:        "",
	} {
		upgraded := upgradedState(t, newMaterializedViewResource, "redshift_materialized_view", `{"database":"sales","schema":"serving","name":"mv",`+prior+`}`)
		assert.Equal(t, expected, upgraded["backup"], prior)
	}
}

// TestGrantStateUpgrade converts every kind of recipient, and an empty schema to the omitted one it meant.
func TestGrantStateUpgrade(t *testing.T) {
	for name, test := range map[string]struct{ prior, id, kind, schema string }{
		"role":         {`{"id":"{\"database_name\":\"sales\",\"role\":\"r\",\"scope\":\"TABLES\"}","database_name":"sales","schema_name":"","role":"r","user":null,"datashare":null,"scope":"TABLES","privileges":["SELECT"]}`, `{"database":"sales","grantee":"r","grantee_type":"ROLE","scope":"TABLES"}`, "ROLE", ""},
		"user":         {`{"id":"{\"database_name\":\"sales\",\"user\":\"r\",\"scope\":\"TABLES\"}","database_name":"sales","schema_name":null,"role":null,"user":"r","datashare":null,"scope":"TABLES","privileges":["SELECT"]}`, `{"database":"sales","grantee":"r","grantee_type":"USER","scope":"TABLES"}`, "USER", ""},
		"datashare":    {`{"id":"{\"database_name\":\"sales\",\"datashare\":\"r\",\"schema_name\":\"s\",\"scope\":\"TABLES\"}","database_name":"sales","schema_name":"s","role":null,"user":null,"datashare":"r","scope":"TABLES","privileges":["SELECT"]}`, `{"database":"sales","grantee":"r","grantee_type":"DATASHARE","schema":"s","scope":"TABLES"}`, "DATASHARE", "s"},
		"before users": {`{"database_name":"sales","schema_name":"s","role":"r","scope":"TABLES","privileges":["SELECT"]}`, "", "ROLE", "s"},
	} {
		t.Run(name, func(t *testing.T) {
			var prior map[string]any
			require.NoError(t, json.Unmarshal([]byte(test.prior), &prior))

			upgraded := upgradedState(t, newGrantResource, "redshift_grant", test.prior)
			assert.Equal(t, test.id, upgraded["id"])
			assert.Equal(t, []string{"sales", "r", test.kind}, []string{upgraded["database"], upgraded["grantee"], upgraded["grantee_type"]})
			schemaName, present := upgraded["schema"]
			assert.Equal(t, test.schema, schemaName)
			assert.Equal(t, test.schema != "", present, "an empty schema becomes null")
		})
	}

	_, err := convertState(&tfprotov6.RawState{JSON: []byte(`{"role":1}`)}, emptyState(t, newGrantResource()).Raw.Type(), renamedAttributes, grantUpgradeRecipient)
	require.ErrorContains(t, err, "decode the recorded role")
}

// TestObjectGrantStateUpgradeRoutines converts the arguments of routine grants as version 0.7 recorded them, and keeps
// the ID that Create would record now.
func TestObjectGrantStateUpgradeRoutines(t *testing.T) {
	for name, test := range map[string]struct {
		id        map[string]string
		arguments string
		expected  map[string]string
		types     string
	}{
		"no arguments": {map[string]string{"object_type": "FUNCTION"}, "null", map[string]string{"object_type": "FUNCTION"}, ""},
		"several":      {map[string]string{"object_type": "FUNCTION", "arguments": "INTEGER, CHARACTER VARYING"}, `"int, varchar(10)"`, map[string]string{"object_type": "FUNCTION", "arguments": "INTEGER, CHARACTER VARYING"}, "int|varchar(10)"},
		"procedure":    {map[string]string{"object_type": "PROCEDURE", "arguments": "NUMERIC"}, `"NUMERIC(10,2)"`, map[string]string{"object_type": "PROCEDURE", "arguments": "NUMERIC"}, "NUMERIC(10,2)"},
		"shared":       {map[string]string{"object_type": "FUNCTION", "database_type": "shared"}, "null", map[string]string{"object_type": "FUNCTION", "database_type": "SHARED"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			id := maps.Clone(test.id)
			maps.Copy(id, map[string]string{"database_name": "sales", "schema_name": "serving", "object_name": "f", "grantee": "readers", "grantee_type": "ROLE"})

			expected := maps.Clone(test.expected)
			maps.Copy(expected, map[string]string{"database": "sales", "schema": "serving", "object": "f", "grantee": "readers", "grantee_type": "ROLE"})

			encoded, err := json.Marshal(identity(id).ValueString())
			require.NoError(t, err)

			upgraded := upgradedState(t, newObjectGrantResource, "redshift_object_grant", `{"id":`+string(encoded)+`,"database_name":"sales","schema_name":"serving","object_name":"f","object_type":"`+id["object_type"]+`","arguments":`+test.arguments+`,"grantee":"readers","grantee_type":"ROLE","privileges":["EXECUTE"]}`)
			assert.Equal(t, identity(expected).ValueString(), upgraded["id"])
			assert.Equal(t, test.types, upgraded["arguments"])
		})
	}
}

// tableReferences lists the types whose table attribute can only name a table; any other reference is a relation.
var tableReferences = []string{"redshift_table", "redshift_policy_grant", "redshift_external_partition", "redshift_external_partitions", "redshift_constraints", "redshift_copy_job"}

// TestAttributeNamesFollowReferences requires that name is the only attribute for an object's own name and that a
// reference is named after what it refers to, so no attribute ends in _name.
func TestAttributeNamesFollowReferences(t *testing.T) {
	check := func(typeName string, schemaType tftypes.Type) {
		for _, name := range schemaTypeNames(schemaType, nil) {
			assert.False(t, strings.HasSuffix(name, "_name"), "%s.%s must be named after what it refers to", typeName, name)
			assert.NotEqual(t, "iam_role", name, "%s must use iam_role_arn", typeName)

			if name == "table" {
				assert.Contains(t, tableReferences, typeName, "a reference that accepts views must be named relation")
			}
		}
	}

	for _, factory := range registeredResources() {
		check("redshift_"+registeredResourceName(factory), emptyState(t, factory()).Raw.Type())
	}

	for _, factory := range New("test")().DataSources(context.Background()) {
		var (
			metadata datasource.MetadataResponse
			response datasource.SchemaResponse
		)

		source := factory()
		source.Metadata(context.Background(), datasource.MetadataRequest{ProviderTypeName: "redshift"}, &metadata)
		source.Schema(context.Background(), datasource.SchemaRequest{}, &response)

		check(metadata.TypeName, response.Schema.Type().TerraformType(context.Background()))
	}
}

// schemaTypeNames collects the attribute names of a schema type and its nested objects.
func schemaTypeNames(schemaType tftypes.Type, names []string) []string {
	switch typed := schemaType.(type) {
	case tftypes.Object:
		for name, nested := range typed.AttributeTypes {
			names = schemaTypeNames(nested, append(names, name))
		}
	case tftypes.List:
		return schemaTypeNames(typed.ElementType, names)
	case tftypes.Set:
		return schemaTypeNames(typed.ElementType, names)
	case tftypes.Map:
		return schemaTypeNames(typed.ElementType, names)
	}

	return names
}
