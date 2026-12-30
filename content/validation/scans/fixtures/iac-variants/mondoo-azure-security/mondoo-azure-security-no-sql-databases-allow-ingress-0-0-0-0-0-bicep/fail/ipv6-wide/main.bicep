resource rule 'Microsoft.Sql/servers/ipv6FirewallRules@2021-11-01' = {
  name: 'example/rule'
  properties: {
    startIPv6Address: '2000::'
    endIPv6Address: '3fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff'
  }
}
