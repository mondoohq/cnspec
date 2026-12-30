resource "azurerm_managed_disk" "example" {
  name                 = "example-disk"
  location             = "westeurope"
  resource_group_name  = "example"
  storage_account_type = "Premium_LRS"
  create_option                    = "FromImage"
  image_reference_id               = "example-image"
  security_type                    = "ConfidentialVM_DiskEncryptedWithCustomerKey"
  secure_vm_disk_encryption_set_id = azurerm_disk_encryption_set.example.id
}
