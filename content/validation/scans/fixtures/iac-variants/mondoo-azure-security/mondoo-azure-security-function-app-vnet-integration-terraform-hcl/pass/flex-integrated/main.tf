resource "azurerm_function_app_flex_consumption" "example" {
  name                        = "example-function"
  resource_group_name         = "example"
  location                    = "westeurope"
  service_plan_id             = azurerm_service_plan.example.id
  storage_container_type      = "blobContainer"
  storage_container_endpoint  = "https://example.blob.core.windows.net/app"
  storage_authentication_type = "SystemAssignedIdentity"
  runtime_name                = "python"
  runtime_version             = "3.12"

  virtual_network_subnet_id = azurerm_subnet.functions.id

  site_config {}
}
