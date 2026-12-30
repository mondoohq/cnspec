resource "azurerm_network_security_group" "example" {
  name                = "example-nsg"
  location            = "westeurope"
  resource_group_name = "example-rg"

  security_rule {
    name                       = "allow-media"
    priority                   = 100
    direction                  = "Inbound"
    access                     = "Allow"
    protocol                   = "Udp"
    source_port_range          = "*"
    source_address_prefixes    = ["10.0.0.0/8", "::/0"]
    destination_port_ranges    = ["5000-6000"]
    destination_address_prefix = "*"
  }
}
