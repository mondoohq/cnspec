resource "azurerm_network_security_rule" "example" {
  resource_group_name         = "example-rg"
  network_security_group_name = "example-nsg"
  name                       = "allow-dns"
  priority                   = 100
  direction                  = "Inbound"
  access                     = "Allow"
  protocol                   = "Udp"
  source_port_range          = "*"
  source_address_prefixes    = ["10.0.0.0/8", "fd00:db8::/32"]
  destination_port_ranges    = ["53"]
  destination_address_prefix = "*"
}
