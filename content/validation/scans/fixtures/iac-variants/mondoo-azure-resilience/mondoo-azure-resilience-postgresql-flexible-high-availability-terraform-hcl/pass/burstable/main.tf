resource "azurerm_postgresql_flexible_server" "example" {
  name                = "example-postgres"
  resource_group_name = "example"
  location            = "westeurope"
  version             = "16"
  sku_name            = "B_Standard_B1ms"
  zone                = "1"
}
