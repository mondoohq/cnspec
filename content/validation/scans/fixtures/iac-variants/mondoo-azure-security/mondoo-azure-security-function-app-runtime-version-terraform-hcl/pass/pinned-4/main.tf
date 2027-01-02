resource "azurerm_windows_function_app" "example" {
  name                       = "example-function"
  resource_group_name        = "example"
  location                   = "westeurope"
  service_plan_id            = azurerm_service_plan.example.id
  storage_account_name       = azurerm_storage_account.example.name
  storage_account_access_key = azurerm_storage_account.example.primary_access_key
  functions_extension_version = "4.0.12345"

  site_config {}
}
