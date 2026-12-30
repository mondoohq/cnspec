resource "azurerm_databricks_workspace" "example" {
  name                = "example-workspace"
  resource_group_name = "example-rg"
  location            = "westeurope"
  sku                 = "standard"
}
