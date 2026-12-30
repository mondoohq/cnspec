targetScope = 'subscription'

resource cloudAppsSetting 'Microsoft.Security/settings@2022-05-01' = {
  name: 'MCAS'
  kind: 'DataExportSettings'
  properties: {
    enabled: false
  }
}
