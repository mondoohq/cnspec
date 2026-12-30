resource networkSecurityGroup 'Microsoft.Network/networkSecurityGroups@2024-05-01' = {
  name: 'example-nsg'
  location: resourceGroup().location
  properties: {
    securityRules: [
      {
        name: 'allow-media'
        properties: {
          priority: 100
          direction: 'Inbound'
          access: 'Allow'
          protocol: 'Udp'
          sourcePortRange: '*'
          sourceAddressPrefixes: [
            '10.0.0.0/8'
            '::/0'
          ]
          destinationPortRanges: [
            '5000-6000'
          ]
          destinationAddressPrefix: '*'
        }
      }
    ]
  }
}
