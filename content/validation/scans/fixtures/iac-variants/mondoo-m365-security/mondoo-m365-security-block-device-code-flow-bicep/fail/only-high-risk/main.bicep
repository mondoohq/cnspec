extension microsoftGraphV1

resource blockDeviceCodeFlow 'Microsoft.Graph/conditionalAccessPolicies@v1.0' = {
  displayName: 'Block device code flow'
  state: 'enabled'
  conditions: {
    clientAppTypes: [
      'all'
    ]
    authenticationFlows: {
      transferMethods: 'deviceCodeFlow'
    }
    signInRiskLevels: [
      'high'
    ]
    applications: {
      includeApplications: [
        'All'
      ]
    }
    users: {
      includeUsers: [
        'All'
      ]
      excludeUsers: [
        '00000000-0000-0000-0000-000000000000'
      ]
    }
  }
  grantControls: {
    operator: 'OR'
    builtInControls: [
      'block'
    ]
  }
}
