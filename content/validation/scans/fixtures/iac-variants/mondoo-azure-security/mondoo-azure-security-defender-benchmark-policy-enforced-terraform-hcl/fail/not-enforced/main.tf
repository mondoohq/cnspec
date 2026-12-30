data "azurerm_subscription" "current" {}

resource "azurerm_subscription_policy_assignment" "benchmark" {
  name                 = "SecurityCenterBuiltIn"
  display_name         = "Microsoft cloud security benchmark"
  policy_definition_id = "/providers/Microsoft.Authorization/policySetDefinitions/1f3afdf9-d0c9-4c3d-847f-89da613e70a8"
  subscription_id      = data.azurerm_subscription.current.id
  enforce              = false
}
