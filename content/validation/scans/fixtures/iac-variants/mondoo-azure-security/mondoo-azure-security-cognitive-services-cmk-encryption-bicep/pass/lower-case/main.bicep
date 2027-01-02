resource account 'Microsoft.CognitiveServices/accounts@2024-10-01' = {
  name: 'example-openai'
  location: resourceGroup().location
  kind: 'OpenAI'
  sku: {
    name: 'S0'
  }
  properties: {
    customSubDomainName: 'example-openai'
    encryption: {
      keySource: 'microsoft.keyvault'
      keyVaultProperties: {
        keyName: 'example-key'
        keyVersion: '1'
        keyVaultUri: 'https://example.vault.azure.net/'
      }
    }
  }
}
