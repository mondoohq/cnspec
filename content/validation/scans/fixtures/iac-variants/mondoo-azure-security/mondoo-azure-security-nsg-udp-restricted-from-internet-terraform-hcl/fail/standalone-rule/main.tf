resource "azurerm_network_security_rule" "example" {
  resource_group_name         = "example-rg"
  network_security_group_name = "example-nsg"
  name                       = "allow-snmp"
  priority                   = 100
  direction                  = "Inbound"
  access                     = "Allow"
  protocol                   = "Udp"
  source_port_range          = "*"
  source_address_prefix      = "*"
  destination_port_range     = "161"
  destination_address_prefix = "*"
}
