resource "azurerm_cosmosdb_account" "example" {
  name                = "example-cosmosdb"
  location            = "westeurope"
  resource_group_name = "example-rg"
  offer_type          = "Standard"
  minimal_tls_version = "Tls12"

  consistency_policy {
    consistency_level = "Session"
  }

  geo_location {
    location          = "westeurope"
    failover_priority = 0
  }
}
