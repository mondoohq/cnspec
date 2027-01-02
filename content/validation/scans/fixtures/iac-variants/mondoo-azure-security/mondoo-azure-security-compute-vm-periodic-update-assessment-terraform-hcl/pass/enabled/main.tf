resource "azurerm_linux_virtual_machine" "linux" {
  name                  = "example-linux"
  resource_group_name   = "example"
  location              = "westeurope"
  size                  = "Standard_D2s_v5"
  admin_username        = var.admin_username
  network_interface_ids = [azurerm_network_interface.example.id]
  patch_assessment_mode = "AutomaticByPlatform"

  os_disk {
    caching              = "ReadWrite"
    storage_account_type = "Premium_LRS"
  }

  source_image_reference {
    publisher = "Canonical"
    offer     = "ubuntu-24_04-lts"
    sku       = "server"
    version   = "latest"
  }
}

resource "azurerm_windows_virtual_machine" "windows" {
  name                  = "example-windows"
  resource_group_name   = "example"
  location              = "westeurope"
  size                  = "Standard_D2s_v5"
  admin_username        = var.admin_username
  admin_password        = var.admin_password
  network_interface_ids = [azurerm_network_interface.example.id]
  patch_assessment_mode = "AutomaticByPlatform"

  os_disk {
    caching              = "ReadWrite"
    storage_account_type = "Premium_LRS"
  }

  source_image_reference {
    publisher = "MicrosoftWindowsServer"
    offer     = "WindowsServer"
    sku       = "2022-datacenter-azure-edition"
    version   = "latest"
  }
}
