resource "azurerm_linux_web_app" "example" {
  name                = "example-webapp"
  resource_group_name = "example"
  location            = "westeurope"
  service_plan_id     = azurerm_service_plan.example.id

  site_config {
    application_stack {
      php_version = "8.5"
    }
  }
}
