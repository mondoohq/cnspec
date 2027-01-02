resource writeAlert 'Microsoft.Insights/activityLogAlerts@2020-10-01' = {
  name: 'example-writeAlert'
  location: 'global'
  properties: {
    enabled: true
    scopes: [
      '/subscriptions/${subscriptionId}'
    ]
    condition: {
      allOf: [
        {
          field: 'category'
          equals: 'Administrative'
        }
        {
          field: 'operationName'
          equals: 'Microsoft.Sql/servers/firewallRules/write'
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

resource deleteAlert 'Microsoft.Insights/activityLogAlerts@2020-10-01' = {
  name: 'example-deleteAlert'
  location: 'global'
  properties: {
    enabled: true
    scopes: [
      subscriptionResourcePath
    ]
    condition: {
      allOf: [
        {
          field: 'category'
          equals: 'Administrative'
        }
        {
          field: 'operationName'
          equals: 'Microsoft.Sql/servers/firewallRules/delete'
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
