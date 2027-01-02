resource "azurerm_role_assignment" "example" {
  scope                = azurerm_management_group.example.id
  role_definition_name = "User Access Administrator"
  principal_id         = var.principal_id
}
