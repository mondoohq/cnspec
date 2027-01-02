resource "azurerm_security_center_contact" "example" {
  name                = "default"
  email               = "security@example.com"
  alert_notifications = true
  alerts_to_admins    = false
}
