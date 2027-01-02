resource "azurerm_backup_policy_file_share" "example" {
  name                = "example-share"
  resource_group_name = "example"
  recovery_vault_name = "example-vault"

  backup {
    frequency = "Daily"
    time      = "23:00"
  }

  retention_daily {
    count = 7
  }
}
