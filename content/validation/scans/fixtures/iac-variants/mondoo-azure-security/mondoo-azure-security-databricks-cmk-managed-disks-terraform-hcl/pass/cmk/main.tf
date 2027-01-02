resource "azurerm_databricks_workspace" "example" {
  name                = "example-workspace"
  resource_group_name = "example-rg"
  location            = "westeurope"
  sku                 = "premium"

  customer_managed_key_enabled                        = true
  managed_disk_cmk_key_vault_key_id                   = azurerm_key_vault_key.example.id
  managed_disk_cmk_rotation_to_latest_version_enabled = true
}
