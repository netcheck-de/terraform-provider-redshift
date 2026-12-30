package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	testresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests in this file pass a value one resource or the AWS provider reports to the argument that typically takes it.

// TestOutboundDatashareARN builds the ARN that consumers and AWS authorizations reference, in every partition, and leaves
// it unknown rather than guessing a region.
func TestOutboundDatashareARN(t *testing.T) {
	metadata := datashareMetadata{producerAccount: types.StringValue("123456789012"), producerNamespace: types.StringValue("11111111-2222-3333-4444-555555555555")}

	for region, expected := range map[string]string{
		"eu-central-1":   "arn:aws:redshift:eu-central-1:123456789012:datashare:11111111-2222-3333-4444-555555555555/source",
		"cn-north-1":     "arn:aws-cn:redshift:cn-north-1:123456789012:datashare:11111111-2222-3333-4444-555555555555/source",
		"us-gov-west-1":  "arn:aws-us-gov:redshift:us-gov-west-1:123456789012:datashare:11111111-2222-3333-4444-555555555555/source",
		"ap-southeast-2": "arn:aws:redshift:ap-southeast-2:123456789012:datashare:11111111-2222-3333-4444-555555555555/source",
	} {
		r := &resourceClient{region: func(context.Context) string { return region }}
		observed := r.outboundDatashareARN(context.Background(), metadata, "source")
		assert.Equal(t, expected, observed.ValueString())

		source, err := parseShare(observed.ValueString())
		require.NoError(t, err, "redshift_database.datashare_arn must accept it")
		assert.Equal(t, "source", source.Name)
	}

	assert.True(t, (&resourceClient{}).outboundDatashareARN(context.Background(), metadata, "source").IsNull())
	assert.True(t, (&resourceClient{region: func(context.Context) string { return "" }}).outboundDatashareARN(context.Background(), metadata, "source").IsNull())
	assert.True(t, (&resourceClient{region: func(context.Context) string { return "eu-central-1" }}).outboundDatashareARN(context.Background(), datashareMetadata{}, "source").IsNull())
}

// TestWarehouseRegion never infers the region of a password connection from the environment, because its host may be in
// another one.
func TestWarehouseRegion(t *testing.T) {
	t.Setenv("AWS_REGION", "eu-west-1")
	t.Setenv("AWS_CONFIG_FILE", "/dev/null")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/dev/null")

	password := &directConnectionModel{Host: types.StringValue("warehouse.example.com")}

	assert.Equal(t, "eu-west-1", providerModel{}.warehouseRegion(context.Background()))
	assert.Equal(t, "eu-central-1", providerModel{Region: types.StringValue("eu-central-1"), Connection: password}.warehouseRegion(context.Background()))
	assert.Empty(t, providerModel{Connection: password}.warehouseRegion(context.Background()))
	assert.Equal(t, "eu-west-1", providerModel{Connection: &directConnectionModel{IAM: &iamConnectionModel{}}}.warehouseRegion(context.Background()))
	assert.Empty(t, providerModel{Profile: types.StringValue("missing")}.warehouseRegion(context.Background()))
}

// TestDatabaseIntegrationAcceptsARN binds the same integration by its identifier or by the ARN the AWS provider reports.
func TestDatabaseIntegrationAcceptsARN(t *testing.T) {
	for _, configured := range []string{
		fakeIntegrationID,
		"arn:aws:redshift:eu-central-1:123456789012:integration:" + fakeIntegrationID,
		"arn:aws:rds:eu-central-1:123456789012:integration:" + fakeIntegrationID,
	} {
		integration := databaseIntegrationModel{IntegrationID: types.StringValue(configured), SourceDatabase: types.StringNull()}
		assert.Equal(t, "FROM INTEGRATION '"+fakeIntegrationID+"'", databaseIntegrationSource(integration).String())
	}
}

// TestDatashareGrantAcceptsNamespaceARN grants to the same namespace by its UUID or by a cluster or Serverless ARN.
func TestDatashareGrantAcceptsNamespaceARN(t *testing.T) {
	const namespace = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	validate := func(value string) bool {
		var resp validator.StringResponse
		datashareNamespaceValidator{}.ValidateString(context.Background(), validator.StringRequest{ConfigValue: types.StringValue(value)}, &resp)

		return !resp.Diagnostics.HasError()
	}
	replaces := func(state, plan types.String) bool {
		var resp stringplanmodifier.RequiresReplaceIfFuncResponse
		datashareNamespaceChanged(context.Background(), planmodifier.StringRequest{StateValue: state, PlanValue: plan}, &resp)

		return resp.RequiresReplace
	}

	for _, configured := range []string{
		namespace,
		"arn:aws:redshift:eu-central-1:123456789012:namespace:" + namespace,
		"arn:aws:redshift-serverless:eu-central-1:123456789012:namespace/" + namespace,
	} {
		assert.True(t, validate(configured), configured)
		assert.False(t, replaces(types.StringValue(namespace), types.StringValue(configured)), configured)

		kind, field, value, err := datashareGrantModel{ConsumerAccount: types.StringNull(), ConsumerNamespace: types.StringValue(configured)}.consumer()
		require.NoError(t, err)
		assert.Equal(t, []string{"NAMESPACE", "consumer_namespace", namespace}, []string{string(kind), field, value})

		fields := map[string]string{"consumer_namespace": configured}
		datashareGrantCanonical(fields)
		assert.Equal(t, namespace, fields["consumer_namespace"])
	}

	for _, invalid := range []string{"warehouse", "arn:aws:redshift:eu-central-1:123456789012:namespace:warehouse", "arn:aws:redshift:eu-central-1:123456789012:cluster:" + namespace} {
		assert.False(t, validate(invalid), invalid)
	}

	assert.True(t, replaces(types.StringValue(namespace), types.StringValue("11111111-2222-3333-4444-555555555555")))
	assert.True(t, replaces(types.StringValue(namespace), types.StringUnknown()))
	assert.True(t, replaces(types.StringNull(), types.StringValue(namespace)))
}

// TestObjectGrantAcceptsLocalDatabaseType treats LOCAL, which redshift_database reports, like an omitted database_type.
func TestObjectGrantAcceptsLocalDatabaseType(t *testing.T) {
	r := newObjectGrantResource().(*privilegeResource)
	fields := map[string]string{"database": "sales", "schema": "serving", "object": "orders", "object_type": "TABLE", "grantee": "readers", "grantee_type": "ROLE"}
	omitted, err := r.target(privilegeObject(t, r, fields, "SELECT"))
	require.NoError(t, err)

	fields["database_type"] = databaseTypeLocal
	data := privilegeObject(t, r, fields, "SELECT")
	require.NoError(t, r.validateConfig(data))
	local, err := r.target(data)
	require.NoError(t, err)
	assert.Equal(t, omitted.grant, local.grant)
	assert.Equal(t, omitted.query, local.query)

	objectGrantCanonical(fields)
	assert.NotContains(t, fields, "database_type", "both spellings name the same grant")

	for name, test := range map[string]struct {
		state, plan types.String
		replaces    bool
	}{
		"omitted to local": {types.StringNull(), types.StringValue("LOCAL"), false},
		"local to omitted": {types.StringValue("local"), types.StringNull(), false},
		"respelled":        {types.StringValue("shared"), types.StringValue("SHARED"), false},
		"local to shared":  {types.StringValue("LOCAL"), types.StringValue("SHARED"), true},
		"shared removed":   {types.StringValue("SHARED"), types.StringNull(), true},
		"unknown":          {types.StringValue("LOCAL"), types.StringUnknown(), true},
	} {
		t.Run(name, func(t *testing.T) {
			var resp stringplanmodifier.RequiresReplaceIfFuncResponse
			objectGrantDatabaseTypeChanged(context.Background(), planmodifier.StringRequest{StateValue: test.state, PlanValue: test.plan}, &resp)
			assert.Equal(t, test.replaces, resp.RequiresReplace)
		})
	}
}

// TestExternalSchemaDefaultRole renders DEFAULT as a keyword, runs no SQL for another case of it, and keeps it although
// the catalog may report the role behind it.
func TestExternalSchemaDefaultRole(t *testing.T) {
	const role = "arn:aws:iam::123456789012:role/spectrum"

	for configured, expected := range map[string]string{"DEFAULT": "IAM_ROLE DEFAULT", "default": "IAM_ROLE DEFAULT", role: "IAM_ROLE '" + role + "'", "SESSION": "IAM_ROLE 'SESSION'", "": ""} {
		assert.Equal(t, expected, externalSchemaIAMRoleClause(configured).String())
	}

	upper := externalSchemaFixture("DATA_CATALOG", "lake")
	upper.GlueDatabase, upper.IAMRoleARN = types.StringValue("lake"), types.StringValue("DEFAULT")
	lower, arn := upper, upper
	lower.IAMRoleARN, arn.IAMRoleARN = types.StringValue("default"), types.StringValue(role)

	statements, err := alterExternalSchemaStatements(upper, lower)
	require.NoError(t, err)
	assert.Empty(t, statements)

	statements, err = alterExternalSchemaStatements(arn, lower)
	require.NoError(t, err)
	assert.Equal(t, []string{`ALTER EXTERNAL SCHEMA "lake" IAM_ROLE DEFAULT`}, statements)

	assert.Equal(t, lower.IAMRoleARN, externalSchemaObservedRole(map[string]string{"IAM_ROLE": role}, lower.IAMRoleARN))
	assert.Equal(t, types.StringValue("other"), externalSchemaObservedRole(map[string]string{"IAM_ROLE": "other"}, arn.IAMRoleARN))

	for _, test := range []struct {
		state, plan types.String
		replaces    bool
	}{{upper.IAMRoleARN, lower.IAMRoleARN, false}, {upper.IAMRoleARN, arn.IAMRoleARN, true}} {
		var resp stringplanmodifier.RequiresReplaceIfFuncResponse

		data := externalSchemaFixture("POSTGRES", "federated")
		request := planmodifier.StringRequest{StateValue: test.state, PlanValue: test.plan}
		state := testState(t, newExternalSchemaResource(), data)
		request.Plan.Schema, request.Plan.Raw = state.Schema, state.Raw
		externalSchemaInPlace("iam_role_arn")(context.Background(), request, &resp)
		assert.Equal(t, test.replaces, resp.RequiresReplace)
	}
}

// TestHostnamesRejectPorts reports the host:port endpoints of the AWS provider while planning, instead of failing to
// resolve them later, and accepts what is no such address.
func TestHostnamesRejectPorts(t *testing.T) {
	connection := func(host string, iam *iamConnectionModel) error {
		data := providerModel{Database: types.StringValue("admin"), Connection: &directConnectionModel{Host: types.StringValue(host), IAM: iam}}
		if iam == nil {
			data.Connection.Username, data.Connection.Password = types.StringValue("admin"), types.StringValue("Secret123")
		}

		return data.validate(false)
	}
	schema := func(sourceType, uri string) error {
		data := externalSchemaFixture(sourceType, "federated")
		data.SourceDatabase, data.URI = types.StringValue("orders"), types.StringValue(uri)

		data.IAMRoleARN = types.StringValue("DEFAULT")
		if sourceType == "MSK" {
			data.SourceDatabase, data.Authentication = types.StringNull(), types.StringValue("IAM")
		} else if sourceType != "HIVE_METASTORE" {
			data.SecretARN = types.StringValue("arn:aws:secretsmanager:eu-central-1:123456789012:secret:orders")
		}

		return validateExternalSchema(data, false)
	}

	for _, iam := range []*iamConnectionModel{nil, {Workgroup: types.StringValue("warehouse")}} {
		for _, host := range []string{"warehouse.example.com:5440", "[2001:db8::1]:5440"} {
			require.ErrorContains(t, connection(host, iam), "set direct_connection.port = 5440", host)
		}

		for _, host := range []string{"warehouse.example.com", "192.0.2.1", "2001:db8::1"} {
			require.NoError(t, connection(host, iam), host)
		}
	}

	for _, sourceType := range []string{"POSTGRES", "MYSQL", "HIVE_METASTORE"} {
		require.ErrorContains(t, schema(sourceType, "orders.example.com:5433"), "set port = 5433", sourceType)
		require.NoError(t, schema(sourceType, "orders.example.com"), sourceType)
	}

	require.NoError(t, schema("MSK", "b-1.example.com:9098"), "a single broker includes its port")
	require.NoError(t, schema("MSK", "b-1.example.com:9098,b-2.example.com:9098"))
	assert.NotPanics(t, func() { _, _ = hostnamePort(types.StringUnknown()) })
}

// TestColumnsTypeIsComplete reports types a table column accepts without losing the length or precision.
func TestColumnsTypeIsComplete(t *testing.T) {
	for expected, row := range map[string]map[string]string{
		"CHARACTER VARYING(64)":    {"data_type": "character varying", "character_maximum_length": "64"},
		"CHARACTER(2)":             {"data_type": "character", "character_maximum_length": "2"},
		"NUMERIC(12,2)":            {"data_type": "numeric", "numeric_precision": "12", "numeric_scale": "2"},
		"INTEGER":                  {"data_type": "integer", "numeric_precision": "32", "numeric_scale": "0"},
		"CHARACTER VARYING(10)":    {"data_type": "character varying(10)", "character_maximum_length": "10"},
		"CHARACTER VARYING":        {"data_type": "character varying"},
		"NUMERIC":                  {"data_type": "numeric", "numeric_precision": "12"},
		"SUPER":                    {"data_type": "super"},
		"TIMESTAMP WITH TIME ZONE": {"data_type": "timestamp with time zone"},
	} {
		assert.Equal(t, expected, columnsType(row))
	}

	assert.Equal(t, "CHARACTER VARYING", columnsType(map[string]string{"data_type": "character varying", "character_maximum_length": "-1"}))
}

// TestProcedureArgumentsSelectOverload passes a procedure's arguments on to an object grant unchanged.
func TestProcedureArgumentsSelectOverload(t *testing.T) {
	var data procedureModel
	data.setSignature("INTEGER, CHARACTER VARYING")
	assert.Equal(t, []attr.Value{types.StringValue("INTEGER"), types.StringValue("CHARACTER VARYING")}, data.InputTypes.Elements())

	signature, err := objectGrantSignature(routineStrings(data.InputTypes))
	require.NoError(t, err)
	assert.Equal(t, data.Signature.ValueString(), string(signature))

	data.setSignature("")
	assert.False(t, data.InputTypes.IsNull(), "a procedure without arguments has an empty list")
	assert.Empty(t, data.InputTypes.Elements())
}

// TestContractDatashareARNOutput reports the ARN of a managed share without an AWS call.
func TestContractDatashareARNOutput(t *testing.T) {
	t.Parallel()

	testresource.UnitTest(t, testresource.TestCase{
		ProtoV6ProviderFactories: tablePlanProviders(&catalog{}),
		Steps: []testresource.TestStep{{
			Config: tableProviderConfig + `
resource "redshift_datashare" "producer" {
  database = "admin"
  name     = "producer"
}
`,
			Check: testresource.TestCheckResourceAttr("redshift_datashare.producer", "arn", "arn:aws:redshift:eu-central-1:123456789012:datashare:11111111-2222-3333-4444-555555555555/producer"),
		}},
	})
}
