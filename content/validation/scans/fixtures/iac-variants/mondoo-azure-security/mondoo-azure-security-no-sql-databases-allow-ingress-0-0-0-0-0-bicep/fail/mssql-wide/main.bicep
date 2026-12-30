resource rule 'Microsoft.Sql/servers/firewallRules@2021-11-01' = {
  name: 'example/rule'
  properties: {
    startIpAddress: '1.0.0.0'
    endIpAddress: '255.255.255.255'
  }
}
