resource postgresServer 'Microsoft.DBforPostgreSQL/flexibleServers@2024-08-01' = {
  name: 'example-postgres'
  location: resourceGroup().location
  sku: {
    name: 'Standard_D2ds_v5'
    tier: 'GeneralPurpose'
  }
  properties: {
    version: '16'
  }
}

resource postgresLogs 'Microsoft.Insights/diagnosticSettings@2021-05-01-preview' = {
  name: 'postgres-logs'
  scope: postgresServer
  properties: {
    workspaceId: resourceId('Microsoft.OperationalInsights/workspaces', 'example-logs')
    logs: [
      {
        category: 'PostgreSQLFlexSessions'
        enabled: true
      }
    ]
  }
}
