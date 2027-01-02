resource "azurerm_mysql_flexible_server" "example" {
  name                = "example-mysql"
  resource_group_name = "example"
  location            = "westeurope"
  sku_name            = "B_Standard_B1ms"
  zone                = "1"
}
