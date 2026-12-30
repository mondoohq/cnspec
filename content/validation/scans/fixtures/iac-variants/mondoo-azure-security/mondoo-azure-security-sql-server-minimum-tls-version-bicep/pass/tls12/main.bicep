resource sqlServer 'Microsoft.Sql/servers@2023-08-01-preview' = {
  name: 'example-sqlserver'
  location: resourceGroup().location
  properties: {
    minimalTlsVersion: '1.2'
    publicNetworkAccess: 'Disabled'
  }
}
