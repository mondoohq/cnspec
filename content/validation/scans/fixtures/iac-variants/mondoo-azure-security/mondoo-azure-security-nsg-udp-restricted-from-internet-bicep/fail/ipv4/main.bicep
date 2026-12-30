resource networkSecurityGroup 'Microsoft.Network/networkSecurityGroups@2024-05-01' = {
  name: 'example-nsg'
  location: resourceGroup().location
  properties: {
    securityRules: [
      {
        name: 'allow-dns'
        properties: {
          priority: 100
          direction: 'Inbound'
          access: 'Allow'
          protocol: 'Udp'
          sourcePortRange: '*'
          sourceAddressPrefix: '0.0.0.0/0'
          destinationPortRange: '53'
          destinationAddressPrefix: '*'
        }
      }
    ]
  }
}
