resource storageAccount 'Microsoft.Storage/storageAccounts@2023-05-01' = {
  name: 'examplestorageaccount'
  location: resourceGroup().location
  sku: {
    name: 'Standard_LRS'
  }
  kind: 'StorageV2'
  properties: {
    minimumTlsVersion: 'TLS1_2'
  }
}

resource fileServices 'Microsoft.Storage/storageAccounts/fileServices@2023-05-01' = {
  parent: storageAccount
  name: 'default'
  properties: {
    protocolSettings: {
      smb: {
        channelEncryption: 'AES-128-GCM;AES-256-GCM'
      }
    }
  }
}
