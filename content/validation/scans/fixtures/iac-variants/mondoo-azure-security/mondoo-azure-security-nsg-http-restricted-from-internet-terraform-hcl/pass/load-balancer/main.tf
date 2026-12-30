resource "azurerm_network_security_group" "example" {
  name                = "example-nsg"
  location            = "westeurope"
  resource_group_name = "example-rg"

  security_rule {
    name                       = "allow-http-from-load-balancer"
    priority                   = 100
    direction                  = "Inbound"
    access                     = "Allow"
    protocol                   = "Tcp"
    source_port_range          = "*"
    source_address_prefix      = "AzureLoadBalancer"
    destination_port_range     = "80"
    destination_address_prefix = "*"
  }
}
