resource scaleSet 'Microsoft.Compute/virtualMachineScaleSets@2024-07-01' = {
  name: 'example-vmss'
  location: resourceGroup().location
  properties: {
    orchestrationMode: 'Flexible'
    platformFaultDomainCount: 1
  }
}
