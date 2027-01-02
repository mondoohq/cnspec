targetScope = 'subscription'

resource benchmark 'Microsoft.Authorization/policyAssignments@2022-06-01' = {
  name: 'SecurityCenterBuiltIn'
  properties: {
    displayName: 'Microsoft cloud security benchmark'
    policyDefinitionId: '/providers/Microsoft.Authorization/policySetDefinitions/1f3afdf9-d0c9-4c3d-847f-89da613e70a8'
    enforcementMode: 'DoNotEnforce'
  }
}
