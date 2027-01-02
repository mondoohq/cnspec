param virtualNetworkId string
param storageAccountId string
param workspaceId string

resource flowLog 'Microsoft.Network/networkWatchers/flowLogs@2024-05-01' = {
  name: 'NetworkWatcher_westeurope/example-vnet-flow-log'
  location: 'westeurope'
  properties: {
    targetResourceId: virtualNetworkId
    storageId: storageAccountId
    enabled: true
    retentionPolicy: {
      enabled: true
      days: 90
    }
    flowAnalyticsConfiguration: {
      networkWatcherFlowAnalyticsConfiguration: {
        enabled: false
        workspaceResourceId: workspaceId
        trafficAnalyticsInterval: 60
      }
    }
  }
}
