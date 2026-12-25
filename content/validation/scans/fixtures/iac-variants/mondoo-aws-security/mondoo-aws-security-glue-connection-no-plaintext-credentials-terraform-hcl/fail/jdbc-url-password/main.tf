# Non-compliant: the JDBC URL carries the password as a parameter.
resource "aws_glue_connection" "fail_example" {
  name = "example"

  connection_properties = {
    JDBC_CONNECTION_URL = "jdbc:mysql://db.example.com:3306/app?user=app&password=example"
    SECRET_ID = "example-db"
  }
}
