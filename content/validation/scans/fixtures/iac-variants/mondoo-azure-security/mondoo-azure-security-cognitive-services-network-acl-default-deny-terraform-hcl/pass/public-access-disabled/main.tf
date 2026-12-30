resource "azurerm_cognitive_account" "example" {
  name                  = "example-openai"
  resource_group_name   = "example"
  location              = "westeurope"
  kind                  = "OpenAI"
  sku_name              = "S0"
  custom_subdomain_name = "example-openai"

  public_network_access_enabled = false
}
