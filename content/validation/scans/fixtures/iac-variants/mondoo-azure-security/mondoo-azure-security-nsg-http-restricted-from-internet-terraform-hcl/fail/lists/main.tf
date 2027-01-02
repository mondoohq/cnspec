resource "azurerm_network_security_group" "example" {
  name                = "example-nsg"
  location            = "westeurope"
  resource_group_name = "example-rg"

  security_rule {
    name                       = "allow-http"
    priority                   = 100
    direction                  = "Inbound"
    access                     = "Allow"
    protocol                   = "Tcp"
    source_port_range          = "*"
    source_address_prefixes    = ["10.0.0.0/8", "::/0"]
    destination_port_ranges    = ["443", "80"]
    destination_address_prefix = "*"
  }
}
