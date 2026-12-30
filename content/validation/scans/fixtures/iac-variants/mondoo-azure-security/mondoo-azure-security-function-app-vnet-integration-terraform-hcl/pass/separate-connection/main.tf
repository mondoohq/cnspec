resource "azurerm_service_plan" "example" {
  name                = "example-plan"
  resource_group_name = "example"
  location            = "westeurope"
  os_type             = "Linux"
  sku_name            = "EP1"
}

resource "azurerm_linux_function_app" "example" {
  name                       = "example-function"
  resource_group_name        = "example"
  location                   = "westeurope"
  service_plan_id            = azurerm_service_plan.example.id
  storage_account_name       = azurerm_storage_account.example.name
  storage_account_access_key = azurerm_storage_account.example.primary_access_key

  site_config {}
}

resource "azurerm_app_service_virtual_network_swift_connection" "example" {
  app_service_id = azurerm_linux_function_app.example.id
  subnet_id      = azurerm_subnet.functions.id
}
