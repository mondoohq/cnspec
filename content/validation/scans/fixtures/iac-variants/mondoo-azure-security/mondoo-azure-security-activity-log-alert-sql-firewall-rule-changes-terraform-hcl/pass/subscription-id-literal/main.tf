resource "azurerm_monitor_activity_log_alert" "write" {
  name                = "example-write"
  resource_group_name = azurerm_resource_group.example.name
  location            = "global"
  scopes              = ["/subscriptions/00000000-0000-0000-0000-000000000000"]

  criteria {
    category       = "Administrative"
    operation_name = "Microsoft.Sql/servers/firewallRules/write"
  }

  action {
    action_group_id = azurerm_monitor_action_group.example.id
  }
}

resource "azurerm_monitor_activity_log_alert" "delete" {
  name                = "example-delete"
  resource_group_name = azurerm_resource_group.example.name
  location            = "global"
  scopes              = [var.subscription_id]

  criteria {
    category       = "Administrative"
    operation_name = "Microsoft.Sql/servers/firewallRules/delete"
  }

  action {
    action_group_id = azurerm_monitor_action_group.example.id
  }
}
