resource "azurerm_network_security_group" "example" {
  name                = "example-nsg"
  location            = "westeurope"
  resource_group_name = "example-rg"

  security_rule {
    name                       = "allow-vpn-from-office"
    priority                   = 100
    direction                  = "Inbound"
    access                     = "Allow"
    protocol                   = "Udp"
    source_port_range          = "*"
    source_address_prefix      = "203.0.113.0/24"
    destination_port_range     = "51820"
    destination_address_prefix = "*"
  }
}
