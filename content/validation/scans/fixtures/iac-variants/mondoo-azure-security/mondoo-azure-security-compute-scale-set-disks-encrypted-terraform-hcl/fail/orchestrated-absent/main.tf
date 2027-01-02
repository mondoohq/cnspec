resource "azurerm_orchestrated_virtual_machine_scale_set" "example" {
  name                = "example-vmss"
  resource_group_name = "example"
  location            = "westeurope"
  sku_name            = "Standard_D2s_v5"
  instances           = 2

  platform_fault_domain_count = 1

  os_profile {
    linux_configuration {
      admin_username = "azureuser"

      admin_ssh_key {
        username   = "azureuser"
        public_key = file("~/.ssh/id_rsa.pub")
      }
    }
  }

  source_image_reference {
    publisher = "Canonical"
    offer     = "0001-com-ubuntu-server-jammy"
    sku       = "22_04-lts-gen2"
    version   = "latest"
  }

  os_disk {
    storage_account_type = "Premium_LRS"
    caching              = "ReadOnly"
  }

  network_interface {
    name    = "example"
    primary = true

    ip_configuration {
      name      = "internal"
      primary   = true
      subnet_id = azurerm_subnet.example.id
    }
  }
}
