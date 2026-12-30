resource "azurerm_network_security_rule" "example" {
  resource_group_name         = "example-rg"
  network_security_group_name = "example-nsg"
  name                       = "allow-http"
  priority                   = 100
  direction                  = "Inbound"
  access                     = "Allow"
  protocol                   = "Tcp"
  source_port_range          = "*"
  source_address_prefix      = "*"
  destination_port_range     = "80"
  destination_address_prefix = "*"
}
