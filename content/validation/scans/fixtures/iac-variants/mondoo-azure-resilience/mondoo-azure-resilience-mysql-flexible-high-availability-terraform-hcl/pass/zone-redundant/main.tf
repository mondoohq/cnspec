resource "azurerm_mysql_flexible_server" "example" {
  name                = "example-mysql"
  resource_group_name = "example"
  location            = "westeurope"
  sku_name            = "GP_Standard_D2ds_v4"
  zone                = "1"

  high_availability {
    mode = "ZoneRedundant"
  }
}
