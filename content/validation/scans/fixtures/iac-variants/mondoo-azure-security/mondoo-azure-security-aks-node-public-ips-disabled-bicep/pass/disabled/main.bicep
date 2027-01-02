resource cluster 'Microsoft.ContainerService/managedClusters@2024-09-01' = {
  name: 'example-aks'
  location: resourceGroup().location
  identity: {
    type: 'SystemAssigned'
  }
  properties: {
    dnsPrefix: 'example'
    agentPoolProfiles: [
      {
        name: 'system'
        mode: 'System'
        count: 2
        vmSize: 'Standard_D2s_v5'
        enableNodePublicIP: false
      }
    ]
  }
}

resource pool 'Microsoft.ContainerService/managedClusters/agentPools@2024-09-01' = {
  parent: cluster
  name: 'apps'
  properties: {
    count: 2
    vmSize: 'Standard_D2s_v5'
    enableNodePublicIP: false
  }
}
