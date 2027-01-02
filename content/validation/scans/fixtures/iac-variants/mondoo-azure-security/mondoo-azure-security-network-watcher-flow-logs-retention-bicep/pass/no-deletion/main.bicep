param virtualNetworkId string
param storageAccountId string

resource flowLog 'Microsoft.Network/networkWatchers/flowLogs@2024-05-01' = {
  name: 'NetworkWatcher_westeurope/example-vnet-flow-log'
  location: 'westeurope'
  properties: {
    targetResourceId: virtualNetworkId
    storageId: storageAccountId
    enabled: true
    retentionPolicy: {
      enabled: false
      days: 7
    }
  }
}
