# Mocked runs for datashares, datashare grants, and datashare privileges. The mocks are shared with composition.tftest.hcl through tests/mocks, so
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

# Observed catalog values that the outputs must pass through unchanged.
override_data {
  target = data.redshift_datashare.producer
  values = {
    publicly_accessible = false
    owner               = "observed_share_owner"
    datashare_id        = 100
    producer_namespace  = "11111111-2222-3333-4444-555555555555"
  }
}
override_data {
  target = data.redshift_datashare_privilege.share_operators
  values = { privileges = ["ALTER", "SHARE"] }
}
# Retain independent identities for the non-verifying inventory outputs.
override_data {
  target = data.redshift_datashares.outbound
  values = { id = "outbound-listing-identity" }
}
override_data {
  target = data.redshift_inbound_datashares.consumer
  values = { id = "inbound-listing-identity" }
}

override_data {
  target = data.redshift_datashare_tables.producer
  values = { id = "producer-tables-identity" }
}

run "datashare_readback_rejects_missing_table_membership" {
  command = apply
  override_data {
    target = data.redshift_datashare_table.source
    values = { exists = false }
  }
  expect_failures = [data.redshift_datashare_table.source]
}

run "datashare_readback_rejects_wrong_future_object_policy" {
  command = apply
  override_data {
    target = data.redshift_datashare_schema.source
    values = { exists = true, include_new = false }
  }
  expect_failures = [data.redshift_datashare_schema.source]
}

run "datashare_readback_rejects_incomplete_table_membership" {
  command = apply
  override_data {
    target = data.redshift_datashare_membership.bulk["TABLES"]
    values = { exists = true, all = false }
  }
  expect_failures = [data.redshift_datashare_membership.bulk["TABLES"]]
}

run "datashare_readback_rejects_incomplete_function_membership" {
  command = apply
  override_data {
    target = data.redshift_datashare_membership.bulk["FUNCTIONS"]
    values = { exists = true, all = false }
  }
  expect_failures = [data.redshift_datashare_membership.bulk["FUNCTIONS"]]
}

run "datashare_readback_rejects_vacuous_helper_coverage" {
  command = apply
  override_data {
    target = data.redshift_functions.bulk_share
    values = { functions = [] }
  }
  expect_failures = [data.redshift_functions.bulk_share]
}

run "datashare_readback_rejects_missing_consumer_grant" {
  command = apply
  override_data {
    target = data.redshift_datashare_grant.consumer
    values = { exists = false }
  }
  expect_failures = [data.redshift_datashare_grant.consumer]
}

override_data {
  target = data.redshift_datashare_memberships.producer
  values = { id = "producer-memberships-identity" }
}

override_data {
  target = data.redshift_datashare_grants.producer
  values = { id = "producer-grants-identity" }
}

override_data {
  target = data.redshift_datashare_privileges.grants
  values = { id = "grants-privileges-identity" }
}

override_data {
  target = data.redshift_datashare_membership.bulk["TABLES"]
  values = { all = true, exists = true }
}

override_data {
  target = data.redshift_datashare_membership.bulk["FUNCTIONS"]
  values = { all = true, exists = true }
}

run "datasharing_apply" {
  command = apply

  assert {
    condition = (
      redshift_datashare_schema.bulk.include_new == false &&
      redshift_datashare_schema.bulk.schema != redshift_datashare_table.source.schema &&
      redshift_datashare_membership.bulk["TABLES"].object_type == "TABLES" &&
      redshift_datashare_membership.bulk["FUNCTIONS"].object_type == "FUNCTIONS" &&
      alltrue([for membership in redshift_datashare_membership.bulk : membership.all]) &&
      alltrue([for membership in data.redshift_datashare_membership.bulk : membership.all && membership.exists]) &&
      output.datasharing.bulk_membership == { TABLES = true, FUNCTIONS = true } &&
      length(redshift_function.bulk_share) == 2 &&
      redshift_function.bulk_share["INTEGER"].name == redshift_function.bulk_share["VARCHAR"].name
    )
    error_message = "Exclusive TABLES and FUNCTIONS owners must cover both overloads in an isolated schema without include_new or explicit membership overlap."
  }

  assert {
    condition = (
      redshift_role.share_operators.name == "example_share_operators" &&
      redshift_datashare_privilege.share_operators.database == redshift_datashare.grants.database &&
      redshift_datashare_privilege.share_operators.datashare == redshift_datashare.grants.name &&
      redshift_datashare_privilege.share_operators.grantee_type == "ROLE" &&
      redshift_datashare_privilege.share_operators.grantee == redshift_role.share_operators.name &&
      redshift_datashare_privilege.share_operators.privileges == toset(["ALTER", "SHARE"]) &&
      data.redshift_datashare_privilege.share_operators.datashare == redshift_datashare.grants.name &&
      data.redshift_datashare_privilege.share_operators.grantee == redshift_role.share_operators.name
    )
    error_message = "The share operator role must hold exactly ALTER and SHARE on the grants share, observed by the lookup."
  }
  assert {
    condition = (
      length(redshift_datashare_grant.lake_formation) == 0 && length(aws_redshift_data_share_authorization.lake_formation) == 0 &&
      data.redshift_datashares.outbound.name == null &&
      data.redshift_inbound_datashares.consumer.name == redshift_datashare.producer.name
    )
    error_message = "Without a Lake Formation account no Data Catalog grant exists, and the listings filter each side of the share."
  }
  assert {
    condition = (
      output.datasharing.producer_owner == "observed_share_owner" && output.datasharing.producer_share_id == 100 &&
      output.datasharing.producer_namespace == "11111111-2222-3333-4444-555555555555" &&
      output.datasharing.share_operator_privileges == toset(["ALTER", "SHARE"]) &&
      data.redshift_datashares.outbound.id == "outbound-listing-identity" && data.redshift_inbound_datashares.consumer.id == "inbound-listing-identity" &&
      output.datasharing.outbound_shares == [for share in data.redshift_datashares.outbound.datashares : share.name] &&
      length(output.datasharing.inbound_shares) == length(data.redshift_inbound_datashares.consumer.inbound_datashares) &&
      length(output.datasharing.grants_share_privileges) == length(data.redshift_datashare_privileges.grants.datashare_privileges)
    )
    error_message = "The datasharing output must pass the observed share metadata, listings, and permissions through unchanged."
  }

  assert {
    condition = (
      data.redshift_datashare_schemas.producer.id == "producer-schemas-identity" &&
      data.redshift_datashare_schemas.producer.database == redshift_datashare.producer.database &&
      data.redshift_datashare_schemas.producer.datashare == redshift_datashare.producer.name &&
      length(output.datasharing.producer_schemas) == length(data.redshift_datashare_schemas.producer.datashare_schemas) &&
      data.redshift_datashare_tables.producer.id == "producer-tables-identity" &&
      data.redshift_datashare_tables.producer.datashare == redshift_datashare.producer.name &&
      data.redshift_datashare_tables.producer.schema == null &&
      output.datasharing.producer_tables == [for item in data.redshift_datashare_tables.producer.datashare_tables : "${item.schema}.${item.relation}"] &&
      data.redshift_datashare_memberships.producer.id == "producer-memberships-identity" &&
      data.redshift_datashare_memberships.producer.datashare == redshift_datashare.producer.name &&
      length(output.datasharing.membership_coverage) == length(data.redshift_datashare_memberships.producer.datashare_memberships) &&
      data.redshift_datashare_grants.producer.id == "producer-grants-identity" &&
      data.redshift_datashare_grants.producer.datashare == redshift_datashare.producer.name &&
      length(output.datasharing.consumers) == length(data.redshift_datashare_grants.producer.datashare_grants) &&
      data.redshift_datashare_privileges.grants.id == "grants-privileges-identity" &&
      data.redshift_datashare_privileges.grants.datashare == redshift_datashare.grants.name &&
      data.redshift_datashare_privileges.grants.grantee == null
    )
    error_message = "The member, coverage, consumer, and permission listings must filter the producer shares and reach the datasharing output."
  }
}

run "datasharing_lake_formation" {
  command = apply

  variables {
    lake_formation_account_id = "333333333333"
  }

  assert {
    condition = (
      length(redshift_datashare_grant.lake_formation) == 1 &&
      redshift_datashare_grant.lake_formation[0].via_data_catalog &&
      redshift_datashare_grant.lake_formation[0].consumer_account == "333333333333" &&
      redshift_datashare_grant.lake_formation[0].consumer_namespace == null &&
      redshift_datashare_grant.lake_formation[0].datashare == redshift_datashare.grants.name &&
      aws_redshift_data_share_authorization.lake_formation[0].consumer_identifier == "DataCatalog/333333333333" &&
      aws_redshift_data_share_authorization.lake_formation[0].data_share_arn == "arn:aws:redshift:eu-central-1:111111111111:datashare:11111111-2222-3333-4444-555555555555/example_share_grants"
    )
    error_message = "A Lake Formation account must receive usage VIA DATA CATALOG on the grants share and the matching DataCatalog authorization."
  }
}

run "datashare_readback_rejects_missing_lake_formation_grant" {
  command = apply
  variables {
    lake_formation_account_id = "333333333333"
  }
  override_data {
    target = data.redshift_datashare_grant.lake_formation[0]
    values = { exists = false }
  }
  expect_failures = [data.redshift_datashare_grant.lake_formation[0]]
}

run "datasharing_rejects_invalid_lake_formation_account" {
  command = plan

  variables {
    lake_formation_account_id = "not-an-account"
  }

  expect_failures = [var.lake_formation_account_id]
}
