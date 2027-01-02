resource rule 'Microsoft.Sql/servers/ipv6FirewallRules@2021-11-01' = {
  name: 'example/rule'
  properties: {
    startIPv6Address: '::'
    endIPv6Address: 'ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff'
  }
}
