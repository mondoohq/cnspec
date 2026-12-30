resource mysqlServer 'Microsoft.DBforMySQL/flexibleServers@2023-12-30' = {
  name: 'example-mysql'
  location: resourceGroup().location
  sku: {
    name: 'Standard_D2ds_v4'
    tier: 'GeneralPurpose'
  }
  properties: {
    version: '8.0.21'
  }
}

resource auditLogEnabled 'Microsoft.DBforMySQL/flexibleServers/configurations@2023-12-30' = {
  parent: mysqlServer
  name: 'audit_log_enabled'
  properties: {
    value: 'ON'
    source: 'user-override'
  }
}

resource auditLogEvents 'Microsoft.DBforMySQL/flexibleServers/configurations@2023-12-30' = {
  parent: mysqlServer
  name: 'audit_log_events'
  properties: {
    value: 'ADMIN,CONNECTION_V2,DCL'
    source: 'user-override'
  }
}
