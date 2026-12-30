resource "azurerm_network_security_group" "example" {
  name                = "example-nsg"
  location            = "westeurope"
  resource_group_name = "example-rg"

  security_rule {
    name                       = "allow-ports"
    priority                   = 100
    direction                  = "Inbound"
    access                     = "Allow"
    protocol                   = "*"
    source_port_range          = "*"
    source_address_prefix      = "Internet"
    destination_port_range     = "1-1024"
    destination_address_prefix = "*"
  }
}
