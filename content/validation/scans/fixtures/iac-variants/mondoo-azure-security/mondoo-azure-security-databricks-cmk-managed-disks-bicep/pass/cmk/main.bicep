resource databricksWorkspace 'Microsoft.Databricks/workspaces@2024-05-01' = {
  name: 'example-workspace'
  location: resourceGroup().location
  sku: {
    name: 'premium'
  }
  properties: {
    managedResourceGroupId: subscriptionResourceId('Microsoft.Resources/resourceGroups', 'example-databricks-managed')
    encryption: {
      entities: {
        managedDisk: {
          keySource: 'Microsoft.Keyvault'
          keyVaultProperties: {
            keyVaultUri: 'https://example-vault.vault.azure.net/'
            keyName: 'databricks-disks'
            keyVersion: '0123456789abcdef0123456789abcdef'
          }
          rotationToLatestKeyVersionEnabled: true
        }
      }
    }
  }
}
