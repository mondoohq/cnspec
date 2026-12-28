resource "aws_glue_connection" "example" {
  name            = "example"
  connection_type = "JDBC"

  connection_properties = {
    JDBC_CONNECTION_URL = "jdbc:postgresql://db.example.com:5432/sales"
    SECRET_ID           = "example-database"
    JDBC_ENFORCE_SSL    = "false"
  }
}
