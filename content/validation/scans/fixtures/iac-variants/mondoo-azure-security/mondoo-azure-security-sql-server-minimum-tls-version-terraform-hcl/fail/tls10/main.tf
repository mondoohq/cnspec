resource "azurerm_mssql_server" "example" {
  name                = "example-sqlserver"
  resource_group_name = "example"
  location            = "westeurope"
  version             = "12.0"
  minimum_tls_version = "1.0"

  azuread_administrator {
    login_username              = "sql-admins"
    object_id                   = "00000000-0000-0000-0000-000000000000"
    azuread_authentication_only = true
  }
}
