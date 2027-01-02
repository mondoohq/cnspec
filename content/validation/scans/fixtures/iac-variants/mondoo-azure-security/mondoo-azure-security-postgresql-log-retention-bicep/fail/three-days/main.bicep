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

resource logfilesDownloadEnable 'Microsoft.DBforPostgreSQL/flexibleServers/configurations@2024-08-01' = {
  parent: postgresServer
  name: 'logfiles.download_enable'
  properties: {
    value: 'on'
    source: 'user-override'
  }
}

resource logfilesRetentionDays 'Microsoft.DBforPostgreSQL/flexibleServers/configurations@2024-08-01' = {
  parent: postgresServer
  name: 'logfiles.retention_days'
  properties: {
    value: '3'
    source: 'user-override'
  }
}
