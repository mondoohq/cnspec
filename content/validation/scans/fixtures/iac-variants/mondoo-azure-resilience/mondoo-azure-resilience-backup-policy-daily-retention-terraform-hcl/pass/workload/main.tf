resource "azurerm_backup_policy_vm_workload" "example" {
  name                = "example-sql"
  resource_group_name = "example"
  recovery_vault_name = "example-vault"
  workload_type       = "SQLDataBase"

  settings {
    time_zone = "UTC"
  }

  protection_policy {
    policy_type = "Full"

    backup {
      frequency = "Daily"
      time      = "23:00"
    }

    retention_daily {
      count = 35
    }
  }

  protection_policy {
    policy_type = "Log"

    backup {
      frequency_in_minutes = 60
    }

    simple_retention {
      count = 15
    }
  }
}
