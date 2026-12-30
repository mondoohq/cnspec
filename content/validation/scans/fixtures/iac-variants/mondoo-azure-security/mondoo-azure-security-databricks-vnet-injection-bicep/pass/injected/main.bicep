resource databricksWorkspace 'Microsoft.Databricks/workspaces@2024-05-01' = {
  name: 'example-workspace'
  location: resourceGroup().location
  sku: {
    name: 'premium'
  }
  properties: {
    managedResourceGroupId: subscriptionResourceId('Microsoft.Resources/resourceGroups', 'example-databricks-managed')
    parameters: {
      enableNoPublicIp: {
        value: true
      }
      customVirtualNetworkId: {
        value: resourceId('Microsoft.Network/virtualNetworks', 'example-vnet')
      }
      customPublicSubnetName: {
        value: 'databricks-public'
      }
      customPrivateSubnetName: {
        value: 'databricks-private'
      }
    }
  }
}
