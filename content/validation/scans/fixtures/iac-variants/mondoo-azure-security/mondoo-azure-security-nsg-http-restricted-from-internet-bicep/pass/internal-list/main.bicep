resource networkSecurityGroup 'Microsoft.Network/networkSecurityGroups@2024-05-01' = {
  name: 'example-nsg'
  location: resourceGroup().location
}

resource securityRule 'Microsoft.Network/networkSecurityGroups/securityRules@2024-05-01' = {
  parent: networkSecurityGroup
  name: 'allow-http'
  properties: {
    priority: 100
    direction: 'Inbound'
    access: 'Allow'
    protocol: 'Tcp'
    sourcePortRange: '*'
    sourceAddressPrefixes: [
      '10.0.0.0/8'
      'fd00:db8::/32'
    ]
    destinationPortRanges: [
      '80'
    ]
    destinationAddressPrefix: '*'
  }
}
