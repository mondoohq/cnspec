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
  identity: {
    type: 'None'
  }
  properties: {
    serverFarmId: appServicePlan.id
  }
}
