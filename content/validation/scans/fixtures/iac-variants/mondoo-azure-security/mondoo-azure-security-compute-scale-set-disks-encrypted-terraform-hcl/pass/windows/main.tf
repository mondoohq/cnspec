variable "admin_password" {
  type      = string
  sensitive = true
}

resource "azurerm_windows_virtual_machine_scale_set" "example" {
  name                = "examplevm"
  resource_group_name = "example"
  location            = "westeurope"
  sku                 = "Standard_D2s_v5"
  instances           = 2
  admin_username      = "azureuser"
  admin_password      = var.admin_password

  source_image_reference {
    publisher = "MicrosoftWindowsServer"
    offer     = "WindowsServer"
    sku       = "2022-datacenter-g2"
    version   = "latest"
  }

  os_disk {
    storage_account_type = "Premium_LRS"
    caching              = "ReadOnly"
    disk_encryption_set_id = azurerm_disk_encryption_set.example.id
  }

  data_disk {
    lun                  = 0
    disk_size_gb         = 128
    storage_account_type = "Premium_LRS"
    caching              = "None"
    disk_encryption_set_id = azurerm_disk_encryption_set.example.id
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
