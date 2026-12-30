resource appServicePlan 'Microsoft.Web/serverfarms@2024-04-01' = {
  name: 'example-plan'
  location: resourceGroup().location
  sku: {
    name: 'EP1'
  }
}

resource site 'Microsoft.Web/sites@2024-04-01' = {
  name: 'example-app'
  location: resourceGroup().location
  kind: 'functionapp,linux'
  properties: {
    serverFarmId: appServicePlan.id
    siteConfig: {
      appSettings: [
        {
          name: 'FUNCTIONS_EXTENSION_VERSION'
          value: '4.0.12345'
        }
      ]
    }
  }
}
