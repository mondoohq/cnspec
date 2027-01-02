resource "azurerm_windows_web_app" "example" {
  name                = "example-webapp"
  resource_group_name = "example"
  location            = "westeurope"
  service_plan_id     = azurerm_service_plan.example.id

  site_config {
    application_stack {
      current_stack                = "java"
      java_version                 = "1.8"
      java_embedded_server_enabled = true
    }
  }
}
