resource managedDisk 'Microsoft.Compute/disks@2024-03-02' = {
  name: 'example-disk'
  location: resourceGroup().location
  sku: {
    name: 'Premium_LRS'
  }
  properties: {
    creationData: {
      createOption: 'FromImage'
    }
    securityProfile: {
      securityType: 'ConfidentialVM_DiskEncryptedWithCustomerKey'
      secureVMDiskEncryptionSetId: resourceId('Microsoft.Compute/diskEncryptionSets', 'example')
    }
  }
}
