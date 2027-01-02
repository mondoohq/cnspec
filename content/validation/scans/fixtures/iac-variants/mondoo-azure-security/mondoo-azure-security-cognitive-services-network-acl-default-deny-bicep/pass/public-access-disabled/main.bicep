resource account 'Microsoft.CognitiveServices/accounts@2024-10-01' = {
  name: 'example-openai'
  location: resourceGroup().location
  kind: 'OpenAI'
  sku: {
    name: 'S0'
  }
  properties: {
    customSubDomainName: 'example-openai'
    publicNetworkAccess: 'Disabled'
  }
}
