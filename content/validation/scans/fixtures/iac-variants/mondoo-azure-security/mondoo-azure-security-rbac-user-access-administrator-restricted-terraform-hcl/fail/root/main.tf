resource "azurerm_role_assignment" "example" {
  scope                = "/"
  role_definition_name = "User Access Administrator"
  principal_id         = var.principal_id
}
