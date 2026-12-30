package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var _ = registerLifecycleExemption("redshift_comment", "TestCommentLifecycle and TestCommentMissingTargets use an annotation fixture.")

var _ = registerValidateConfigCase("comment", validateConfigCase{
	new:     newCommentResource,
	valid:   commentModel{Database: types.StringValue("analytics"), ObjectType: types.StringValue("SCHEMA"), Object: types.StringValue("serving"), Text: types.StringValue("note")},
	invalid: commentModel{Database: types.StringValue("analytics"), ObjectType: types.StringValue("TABLE"), Object: types.StringValue("t"), Text: types.StringValue("note")},
	unknown: commentModel{Database: types.StringValue("analytics"), ObjectType: types.StringValue("TABLE"), Object: types.StringValue("t"), Schema: types.StringUnknown(), Text: types.StringValue("note")},
})

var _ = registerReplacementPolicy("redshift_comment", map[string]replaceRule{
	"database":    replaceAlways,
	"schema":      replaceAlways,
	"object_type": replaceAlways,
	"object":      replaceAlways,
	"column":      replaceAlways,
	"constraint":  replaceAlways,
	"text":        replaceNever,
})

// schemaComment supplies an annotation on a local schema for lifecycle tests.
func schemaComment() commentModel {
	return commentModel{Database: types.StringValue("analytics"), ObjectType: types.StringValue("SCHEMA"), Object: types.StringValue("serving"), Schema: types.StringNull(), Column: types.StringNull(), Text: types.StringValue("after")}
}

// TestCommentLifecycle checks annotation mutation, cleanup, and errors at every SQL boundary.
func TestCommentLifecycle(t *testing.T) {
	for _, operation := range []string{"create", "read", "update", "delete"} {
		t.Run(operation, func(t *testing.T) {
			queries := 0
			for failAt := 0; failAt <= queries; failAt++ {
				calls, text := 0, "before"
				client := queryFunc(func(_ context.Context, connection sqlclient.Connection, sql string, _ map[string]string) ([]sqlclient.Row, error) {
					calls++
					if calls == failAt {
						return nil, errors.New("injected query failure")
					}

					if strings.HasPrefix(sql, "SELECT database_name") {
						return []sqlclient.Row{{"database_name": "analytics"}}, nil
					}

					assert.Equal(t, "analytics", connection.Database)

					if strings.HasPrefix(sql, "COMMENT ON") {
						text = ""
						if !strings.HasSuffix(sql, " IS NULL") {
							text = literals.FindStringSubmatch(sql)[1]
						}

						return nil, nil
					}

					return []sqlclient.Row{{"text": text}}, nil
				})
				r := &commentResource{testResourceClient(client)}

				state, diagnostics := invokeWithState(t, r, operation, schemaComment())
				if failAt == 0 {
					require.False(t, diagnostics.HasError(), "%v", diagnostics)

					queries = calls
				} else {
					require.True(t, diagnostics.HasError(), "query %d", failAt)

					if operation == "read" || operation == "delete" {
						assert.True(t, state.Raw.Equal(testState(t, r, schemaComment()).Raw), "query failure must preserve prior state")
					}

					if operation == "create" && text == "after" {
						assert.False(t, state.Raw.IsNull(), "a written comment must remain tracked")
						assert.True(t, state.Raw.IsFullyKnown())
					}
				}
			}
		})
	}
}

// TestCommentTargets validates catalog routing and safely quoted identifiers for all supported object kinds.
func TestCommentTargets(t *testing.T) {
	for _, test := range []struct {
		kind, schema, column, name string
		valid                      bool
	}{
		{"DATABASE", "", "", "analytics", true},
		{"DATABASE", "", "", "other", false},
		{"SCHEMA", "", "", "serving", true},
		{"SCHEMA", "invalid", "", "serving", false},
		{"TABLE", "serving", "", "table", true},
		{"VIEW", "serving", "", "view", true},
		{"COLUMN", "serving", "column", "table", true},
		{"COLUMN", "serving", "", "table", false},
		{"TABLE", "", "", "table", false},
		{"TABLE", "serving", "column", "table", false},
		{"CONSTRAINT", "serving", "", "table", false},
		{"unknown", "", "", "table", false},
	} {
		data := schemaComment()
		data.ObjectType, data.Schema, data.Column, data.Object = types.StringValue(test.kind), types.StringValue(test.schema), types.StringValue(test.column), types.StringValue(test.name)
		statement, query, err := commentTarget(data)
		assert.Equal(t, test.valid, err == nil)

		if test.valid {
			assert.Contains(t, statement.String(), `"`+test.name+`"`)

			_, parameters, err := query.Build()
			require.NoError(t, err)
			assert.Equal(t, test.name, parameters["name"])
		}
	}
}

// TestCommentMissingTargets checks database/object disappearance and ambiguous catalog identities.
func TestCommentMissingTargets(t *testing.T) {
	for _, mode := range []string{"database", "object", "ambiguous", "type"} {
		data := schemaComment()
		r := &commentResource{testResourceClient(queryFunc(func(_ context.Context, _ sqlclient.Connection, sql string, _ map[string]string) ([]sqlclient.Row, error) {
			if mode == "database" || (mode == "object" && !strings.HasPrefix(sql, "SELECT database_name")) {
				return nil, nil
			}

			rows := []sqlclient.Row{{"text": "after"}}
			if mode == "ambiguous" && !strings.HasPrefix(sql, "SELECT database_name") {
				rows = append(rows, rows[0])
			}

			return rows, nil
		}))}

		if mode == "type" {
			data.ObjectType = types.StringValue("unknown")
		}

		found, err := r.read(context.Background(), &data)
		assert.False(t, found)

		if mode == "database" || mode == "object" {
			require.NoError(t, err)

			for _, operation := range []string{"create", "read", "update", "delete"} {
				state, diagnostics := invokeWithState(t, r, operation, data)
				assert.Equal(t, operation == "create" || operation == "update", diagnostics.HasError())

				if operation == "read" {
					assert.True(t, state.Raw.IsNull(), "a missing comment target must remove the resource from state")
				}
			}
		} else {
			require.Error(t, err)
		}
	}
}

// TestCommentConvergence checks no-op updates, empty annotations, and ineffective writes.
func TestCommentConvergence(t *testing.T) {
	for _, text := range []string{"after", "before", ""} {
		r := &commentResource{testResourceClient(queryFunc(func(_ context.Context, _ sqlclient.Connection, sql string, _ map[string]string) ([]sqlclient.Row, error) {
			if strings.HasPrefix(sql, "COMMENT") {
				return nil, nil
			}

			return []sqlclient.Row{{"text": text}}, nil
		}))}
		data := schemaComment()
		assert.Equal(t, text != "after", r.reconcile(context.Background(), data, false) != nil)
		data.Text = types.StringValue("")
		assert.Equal(t, text != "", r.reconcile(context.Background(), data, false) != nil)
	}
}

// TestCommentImport restores optional column/schema identity and rejects invalid IDs.
func TestCommentImport(t *testing.T) {
	r := &commentResource{testResourceClient(nil)}

	var metadata resource.MetadataResponse
	r.Metadata(context.Background(), resource.MetadataRequest{ProviderTypeName: "redshift"}, &metadata)
	assert.Equal(t, "redshift_comment", metadata.TypeName)

	for _, id := range []string{"invalid", `{"database":"analytics","object_type":"COLUMN","object":"table","schema":"serving","column":"column"}`} {
		resp := resource.ImportStateResponse{State: testState(t, r, schemaComment())}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, &resp)
		assert.Equal(t, id == "invalid", resp.Diagnostics.HasError())
	}

	data := schemaComment()
	data.ObjectType, data.Object, data.Schema, data.Column = types.StringValue("COLUMN"), types.StringValue("table"), types.StringValue("serving"), types.StringValue("column")
	r.resourceClient = testResourceClient(queryFunc(func(context.Context, sqlclient.Connection, string, map[string]string) ([]sqlclient.Row, error) {
		return []sqlclient.Row{{"text": "after"}}, nil
	}))
	require.False(t, invoke(t, r, "create", data).HasError())
}

// TestCommentCreateRejectsInvalidTargetBeforeState keeps invalid targets out of state so they cannot block refresh.
func TestCommentCreateRejectsInvalidTargetBeforeState(t *testing.T) {
	r := &commentResource{testResourceClient(queryFunc(func(_ context.Context, _ sqlclient.Connection, sql string, _ map[string]string) ([]sqlclient.Row, error) {
		return nil, fmt.Errorf("unexpected SQL %q", sql)
	}))}
	data := commentModel{ID: types.StringNull(), Database: types.StringValue("analytics"), Schema: types.StringValue("serving"), ObjectType: types.StringValue("DATABASE"), Object: types.StringValue("analytics"), Column: types.StringNull(), Text: types.StringValue("note")}
	plan := testState(t, r, data)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema, Raw: tftypes.NewValue(plan.Raw.Type(), nil)}}
	r.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan(plan)}, &resp)
	require.True(t, resp.Diagnostics.HasError())
	assert.True(t, resp.State.Raw.IsNull(), "invalid target must not be recorded in state")
}

// TestCommentKnownTargetRejectsMismatchedNames rejects unsupported object types and names the target type does not take.
func TestCommentKnownTargetRejectsMismatchedNames(t *testing.T) {
	for _, test := range []struct {
		data    commentModel
		message string
	}{
		{commentModel{ObjectType: types.StringValue("FUNCTION")}, "unsupported"},
		{commentModel{ObjectType: types.StringValue("SCHEMA"), Schema: types.StringValue("public")}, "does not accept"},
		{commentModel{ObjectType: types.StringValue("SCHEMA"), Constraint: types.StringValue("pk")}, "constraint"},
		{commentModel{ObjectType: types.StringValue("TABLE"), Schema: types.StringValue("public")}, "object"},
	} {
		require.ErrorContains(t, commentKnownTarget(test.data), test.message)
	}
}
