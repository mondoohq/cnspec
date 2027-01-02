resource "azurerm_storage_account" "example" {
  name                     = "examplestorageaccount"
  resource_group_name      = "example-rg"
  location                 = "westeurope"
  account_tier             = "Standard"
  account_replication_type = "LRS"

  is_hns_enabled = true

  blob_properties {
    container_delete_retention_policy {
      days = 14
    }
  }
}
