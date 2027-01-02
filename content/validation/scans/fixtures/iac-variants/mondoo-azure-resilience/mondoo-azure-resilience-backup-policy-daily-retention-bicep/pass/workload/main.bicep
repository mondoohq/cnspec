resource backupPolicy 'Microsoft.RecoveryServices/vaults/backupPolicies@2024-04-01' = {
  name: 'example-vault/example-sql'
  properties: {
    backupManagementType: 'AzureWorkload'
    workLoadType: 'SQLDataBase'
    subProtectionPolicy: [
      {
        policyType: 'Full'
        retentionPolicy: {
          retentionPolicyType: 'LongTermRetentionPolicy'
          dailySchedule: {
            retentionTimes: [
              '2024-01-01T23:00:00Z'
            ]
            retentionDuration: {
              count: 35
              durationType: 'Days'
            }
          }
        }
      }
    ]
  }
}
