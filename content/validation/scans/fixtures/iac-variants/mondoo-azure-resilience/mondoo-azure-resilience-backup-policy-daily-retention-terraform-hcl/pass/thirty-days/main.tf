resource "azurerm_backup_policy_vm" "example" {
  name                = "example-daily"
  resource_group_name = "example"
  recovery_vault_name = "example-vault"

  backup {
    frequency = "Daily"
    time      = "23:00"
  }

  retention_daily {
    count = 30
  }
}
