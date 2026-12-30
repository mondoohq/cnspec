resource rule 'Microsoft.DBforPostgreSQL/flexibleServers/firewallRules@2024-08-01' = {
  name: 'example/rule'
  properties: {
    startIpAddress: '1.0.0.0'
    endIpAddress: '255.255.255.255'
  }
}
