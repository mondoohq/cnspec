targetScope = 'subscription'

resource securityContact 'Microsoft.Security/securityContacts@2023-12-01-preview' = {
  name: 'default'
  properties: {
    isEnabled: true
    emails: 'security@example.com'
    notificationsByRole: {
      state: 'On'
      roles: [
        'Owner'
      ]
    }
    notificationsSources: [
      {
        sourceType: 'Alert'
        minimalSeverity: 'Medium'
      }
      {
        sourceType: 'AttackPath'
        minimalRiskLevel: 'Critical'
      }
    ]
  }
}
