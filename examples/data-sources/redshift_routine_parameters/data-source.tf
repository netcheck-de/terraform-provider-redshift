data "redshift_routine_parameters" "upper" {
  database     = "warehouse"
  schema       = "public"
  routine      = "f_upper"
  routine_type = "FUNCTION"
}

output "upper_inputs" {
  value = [for parameter in data.redshift_routine_parameters.upper.routine_parameters : parameter.type if parameter.mode == "IN"]
}
