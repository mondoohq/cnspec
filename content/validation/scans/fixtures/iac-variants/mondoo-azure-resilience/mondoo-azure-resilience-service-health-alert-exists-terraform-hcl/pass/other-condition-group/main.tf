data "azurerm_subscription" "current" {}

resource "azurerm_monitor_activity_log_alert" "service_health" {
  name                = "example-service-health"
  resource_group_name = azurerm_resource_group.example.name
  location            = "global"
  scopes              = [data.azurerm_subscription.current.id]

  criteria {
    category = "ServiceHealth"

    service_health {
      locations = ["West Europe"]
    }
  }

  action {
    action_group_id = azurerm_monitor_action_group.example.id
  }
}
