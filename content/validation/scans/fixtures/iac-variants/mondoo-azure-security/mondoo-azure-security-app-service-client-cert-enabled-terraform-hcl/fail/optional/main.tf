resource "azurerm_linux_web_app" "example" {
  name                = "example-webapp"
  resource_group_name = "example"
  location            = "westeurope"
  service_plan_id     = azurerm_service_plan.example.id
  client_certificate_enabled = true
  client_certificate_mode    = "Optional"

  site_config {}
}
