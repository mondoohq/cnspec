resource "azurerm_cognitive_account" "example" {
  name                  = "example-openai"
  resource_group_name   = "example"
  location              = "westeurope"
  kind                  = "OpenAI"
  sku_name              = "S0"
  custom_subdomain_name = "example-openai"
}

resource "azurerm_private_endpoint" "example" {
  name                = "example-endpoint"
  resource_group_name = "example"
  location            = "westeurope"
  subnet_id           = azurerm_subnet.example.id

  private_service_connection {
    name                           = "example-connection"
    private_connection_resource_id = azurerm_cognitive_account.example.id
    subresource_names              = ["account"]
    is_manual_connection           = false
  }
}
