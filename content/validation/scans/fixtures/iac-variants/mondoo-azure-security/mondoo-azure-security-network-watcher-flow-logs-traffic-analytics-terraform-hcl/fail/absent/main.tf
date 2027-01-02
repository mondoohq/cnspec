resource "azurerm_network_watcher_flow_log" "example" {
  name                 = "example-vnet-flow-log"
  network_watcher_name = "NetworkWatcher_westeurope"
  resource_group_name  = "NetworkWatcherRG"
  target_resource_id   = azurerm_virtual_network.example.id
  storage_account_id   = azurerm_storage_account.example.id
  enabled              = true

  retention_policy {
    enabled = true
    days    = 90
  }
}
