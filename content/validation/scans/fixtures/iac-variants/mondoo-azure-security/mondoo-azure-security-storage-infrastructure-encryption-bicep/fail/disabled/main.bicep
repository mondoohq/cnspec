resource storageAccount 'Microsoft.Storage/storageAccounts@2023-05-01' = {
  name: 'examplestorageaccount'
  location: resourceGroup().location
  sku: {
    name: 'Standard_LRS'
  }
  kind: 'StorageV2'
  properties: {
    minimumTlsVersion: 'TLS1_2'
    encryption: {
      keySource: 'Microsoft.Storage'
      requireInfrastructureEncryption: false
    }
  }
}
