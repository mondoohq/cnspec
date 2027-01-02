resource networkSecurityGroup 'Microsoft.Network/networkSecurityGroups@2024-05-01' = {
  name: 'example-nsg'
  location: resourceGroup().location
  properties: {
    securityRules: [
      {
        name: 'allow-web'
        properties: {
          priority: 100
          direction: 'Inbound'
          access: 'Allow'
          protocol: 'Tcp'
          sourcePortRange: '*'
          sourceAddressPrefix: 'Internet'
          destinationPortRanges: [
            '81'
            '443'
            '8000-8080'
            '180'
          ]
          destinationAddressPrefix: '*'
        }
      }
    ]
  }
}
