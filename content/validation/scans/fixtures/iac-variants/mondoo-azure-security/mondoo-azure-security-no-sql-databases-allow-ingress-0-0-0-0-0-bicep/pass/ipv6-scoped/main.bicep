resource rule 'Microsoft.Sql/servers/ipv6FirewallRules@2021-11-01' = {
  name: 'example/rule'
  properties: {
    startIPv6Address: '2001:db8:0:1::'
    endIPv6Address: '2001:db8:0:1:ffff:ffff:ffff:ffff'
  }
}
