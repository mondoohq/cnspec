param adminUsername string

resource vm 'Microsoft.Compute/virtualMachines@2024-07-01' = {
  name: 'example-vm'
  location: resourceGroup().location
  properties: {
    hardwareProfile: {
      vmSize: 'Standard_D2s_v5'
    }
    osProfile: {
      computerName: 'example-vm'
      adminUsername: adminUsername
      windowsConfiguration: {
        provisionVMAgent: true
        patchSettings: {
          assessmentMode: 'AutomaticByPlatform'
        }
      }
    }
    networkProfile: {
      networkInterfaces: [
        {
          id: nic.id
        }
      ]
    }
  }
}
