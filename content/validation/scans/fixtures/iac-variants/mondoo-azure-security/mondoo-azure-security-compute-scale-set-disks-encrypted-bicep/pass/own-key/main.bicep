resource scaleSet 'Microsoft.Compute/virtualMachineScaleSets@2024-07-01' = {
  name: 'example-vmss'
  location: resourceGroup().location
  properties: {
    virtualMachineProfile: {
      storageProfile: {
        osDisk: {
          createOption: 'FromImage'
          managedDisk: {
            storageAccountType: 'Premium_LRS'
            diskEncryptionSet: {
              id: resourceId('Microsoft.Compute/diskEncryptionSets', 'example')
            }
          }
        }
        dataDisks: [
          {
            lun: 0
            createOption: 'Empty'
            diskSizeGB: 128
            managedDisk: {
              storageAccountType: 'Premium_LRS'
              diskEncryptionSet: {
                id: resourceId('Microsoft.Compute/diskEncryptionSets', 'example')
              }
            }
          }
        ]
      }
    }
  }
}
