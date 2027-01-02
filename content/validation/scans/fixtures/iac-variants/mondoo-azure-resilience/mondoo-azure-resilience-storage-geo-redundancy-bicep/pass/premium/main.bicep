resource storageAccount 'Microsoft.Storage/storageAccounts@2023-05-01' = {
  name: 'examplestorageaccount'
  location: resourceGroup().location
  sku: {
    name: 'Premium_LRS'
  }
  kind: 'BlockBlobStorage'
  properties: {
    minimumTlsVersion: 'TLS1_2'
  }
}
