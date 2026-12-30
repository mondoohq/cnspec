resource scaleSet 'Microsoft.Compute/virtualMachineScaleSets@2024-07-01' = {
  name: 'example-vmss'
  location: resourceGroup().location
  properties: {
    virtualMachineProfile: {
      storageProfile: {
        osDisk: {
          createOption: 'FromImage'
          diffDiskSettings: {
            option: 'Local'
          }
        }
      }
    }
  }
}
