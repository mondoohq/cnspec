resource managedDisk 'Microsoft.Compute/disks@2024-03-02' = {
  name: 'example-disk'
  location: resourceGroup().location
  sku: {
    name: 'Premium_LRS'
  }
  properties: {
    creationData: {
      createOption: 'Empty'
    }
    diskSizeGB: 128
    encryption: {
      type: 'EncryptionAtRestWithPlatformAndCustomerKeys'
      diskEncryptionSetId: resourceId('Microsoft.Compute/diskEncryptionSets', 'example')
    }
  }
}
