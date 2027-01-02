resource rule 'Microsoft.DBforMySQL/flexibleServers/firewallRules@2023-12-30' = {
  name: 'example/rule'
  properties: {
    startIpAddress: '1.0.0.0'
    endIpAddress: '255.255.255.255'
  }
}
