resource appServicePlan 'Microsoft.Web/serverfarms@2024-04-01' = {
  name: 'example-plan'
  location: resourceGroup().location
  sku: {
    name: 'B1'
  }
}

resource site 'Microsoft.Web/sites@2024-04-01' = {
  name: 'example-app'
  location: resourceGroup().location
  kind: 'functionapp,linux'
  properties: {
    serverFarmId: appServicePlan.id
    siteConfig: {
      linuxFxVersion: 'PYTHON|3.8'
    }
  }
}
