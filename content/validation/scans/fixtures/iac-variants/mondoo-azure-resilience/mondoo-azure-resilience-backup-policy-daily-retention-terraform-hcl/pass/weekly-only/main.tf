resource "azurerm_backup_policy_vm" "example" {
  name                = "example-weekly"
  resource_group_name = "example"
  recovery_vault_name = "example-vault"

  backup {
    frequency = "Weekly"
    time      = "23:00"
    weekdays  = ["Sunday"]
  }

  retention_weekly {
    count    = 12
    weekdays = ["Sunday"]
  }
}
