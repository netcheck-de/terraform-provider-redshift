# Mocked runs for functions and procedures. The mocks are shared with composition.tftest.hcl through tests/mocks, so
# this block adds runs and assertions here without editing the composition suite.
mock_provider "aws" {
  alias  = "producer"
  source = "./tests/mocks/aws_producer"
}

mock_provider "aws" {
  alias  = "consumer"
  source = "./tests/mocks/aws_consumer"
}

mock_provider "random" {
  source = "./tests/mocks/random"
}

mock_provider "redshift" {
  alias  = "producer"
  source = "./tests/mocks/redshift_producer"
}
mock_provider "redshift" {
  alias  = "consumer"
  source = "./tests/mocks/redshift_consumer"
}
mock_provider "redshift" { alias = "producer_data_api_iam" }
mock_provider "redshift" { alias = "consumer_data_api_iam" }
mock_provider "redshift" { alias = "producer_direct_iam" }
mock_provider "redshift" { alias = "consumer_direct_iam" }
mock_provider "redshift" { alias = "producer_direct_password" }
mock_provider "redshift" { alias = "consumer_direct_password" }

# Shared observations use canonical types and keep independently observed catalog owners/IDs.
override_data {
  target = data.redshift_functions.local
  values = { id = "functions-listing-identity" }
}
override_data {
  target = data.redshift_procedures.local
  values = { id = "procedures-listing-identity" }
}
run "routines_apply" {
  command = apply

  assert {
    condition = (
      redshift_function.label.database == redshift_schema.local.database &&
      redshift_function.label.schema == redshift_schema.local.name &&
      redshift_function.label.arguments == tolist(["INT", "VARCHAR(64)"]) &&
      redshift_function.label.return_type == "VARCHAR(128)" && redshift_function.label.volatility == "IMMUTABLE"
    )
    error_message = "The function must live in the consumer workspace schema with its configured overload."
  }
  assert {
    condition = (
      data.redshift_function.label.name == redshift_function.label.name &&
      data.redshift_function.label.arguments == redshift_function.label.arguments
    )
    error_message = "The function lookup must select the managed overload."
  }
  assert {
    condition = (
      redshift_object_grant.loader_label.object_type == "FUNCTION" &&
      redshift_object_grant.loader_label.schema == redshift_function.label.schema &&
      redshift_object_grant.loader_label.object == redshift_function.label.name &&
      redshift_object_grant.loader_label.arguments == tolist(["INT", "VARCHAR(64)"]) &&
      redshift_object_grant.loader_label.grantee == redshift_user.loader.name &&
      redshift_object_grant.loader_label.privileges == toset(["EXECUTE"]) &&
      redshift_object_grant.loader_label.grant_option_privileges == toset(["EXECUTE"])
    )
    error_message = "The loader must hold EXECUTE with grant option on exactly the managed function overload."
  }
  assert {
    condition = (
      redshift_procedure.scale.schema == redshift_schema.local.name &&
      length(redshift_procedure.scale.argument) == 3 &&
      redshift_procedure.scale.argument[2].mode == "OUT" &&
      redshift_procedure.scale.configuration["search_path"] == redshift_schema.local.name &&
      strcontains(redshift_procedure.scale.body, "f_example_label(")
    )
    error_message = "The procedure must declare its IN, INOUT, and OUT arguments and resolve the function through search_path."
  }
  assert {
    condition = (
      data.redshift_procedure.scale.arguments == tolist(["INTEGER", "BIGINT"])
    )
    error_message = "The procedure lookup must select the overload by the IN and INOUT types of the argument blocks only."
  }
  assert {
    condition = (
      data.redshift_functions.local.id == "functions-listing-identity" &&
      data.redshift_functions.local.database == redshift_schema.local.database &&
      data.redshift_functions.local.schema == redshift_schema.local.name &&
      data.redshift_procedures.local.id == "procedures-listing-identity" &&
      data.redshift_procedures.local.database == redshift_schema.local.database &&
      data.redshift_procedures.local.schema == redshift_schema.local.name
    )
    error_message = "The routine listings must cover the consumer workspace schema."
  }
  # Terraform mocks cannot populate nested list attributes, so the listings stay empty here; the Go tests cover their
  # contents, and this checks that the outputs are derived from the listings alone.
  assert {
    condition     = output.routines.functions == [] && output.routines.procedures == []
    error_message = "The routines output must expose only what the routine listings observe."
  }
  assert {
    condition = (
      output.routines.function.signature == "INTEGER, CHARACTER VARYING" &&
      output.routines.function.owner == "observed_function_owner" &&
      output.routines.procedure.signature == "INTEGER, BIGINT" &&
      output.routines.procedure.security == "INVOKER" &&
      output.routines.procedure.id == "procedure-lookup-identity"
    )
    error_message = "The routines output must expose the observed lookups."
  }
}

run "function_readback_rejects_wrong_volatility" {
  command = apply
  override_data {
    target = data.redshift_function.label
    values = {
      signature              = "INTEGER, CHARACTER VARYING", return_type = "CHARACTER VARYING", language = "SQL", volatility = "VOLATILE"
      definition_fingerprint = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
    }
  }
  expect_failures = [data.redshift_function.label]
}

run "procedure_readback_rejects_missing_out_parameter" {
  command = apply
  override_data {
    target = data.redshift_procedure.scale
    values = { signature = "INTEGER, BIGINT", security = "INVOKER", argument = [] }
  }
  expect_failures = [data.redshift_procedure.scale]
}

run "routine_grant_readback_rejects_missing_grant_option" {
  command = apply
  override_data {
    target = data.redshift_object_grant.loader_label
    values = { privileges = ["EXECUTE"], grant_option_privileges = [] }
  }
  expect_failures = [data.redshift_object_grant.loader_label]
}
