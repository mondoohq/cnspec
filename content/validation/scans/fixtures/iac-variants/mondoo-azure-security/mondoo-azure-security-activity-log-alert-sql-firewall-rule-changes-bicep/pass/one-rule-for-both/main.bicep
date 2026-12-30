resource changeAlert 'Microsoft.Insights/activityLogAlerts@2020-10-01' = {
  name: 'example-changes'
  location: 'global'
  properties: {
    scopes: [
      subscription().id
    ]
    condition: {
      allOf: [
        {
          field: 'category'
          equals: 'Administrative'
        }
        {
          anyOf: [
            {
              field: 'operationName'
              equals: 'Microsoft.Sql/servers/firewallRules/write'
            }
            {
              field: 'operationName'
              equals: 'Microsoft.Sql/servers/firewallRules/delete'
            }
          ]
        }
      ]
    }
    actions: {
      actionGroups: [
        {
          actionGroupId: actionGroup.id
        }
      ]
    }
  }
}
