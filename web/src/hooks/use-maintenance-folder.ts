import { useEffect, useState, useSyncExternalStore } from 'react'
import { useMutation } from '@tanstack/react-query'
import { chooseMaintenanceFolder, maintenanceFolderStore, maintenanceFolderSupported } from '@/lib/maintenance-folder'

export function useMaintenanceFolder() {
  const root = useSyncExternalStore(maintenanceFolderStore.subscribe, maintenanceFolderStore.snapshot)
  const [loadError, setLoadError] = useState<unknown>(null)
  const [loading, setLoading] = useState(maintenanceFolderSupported)
  useEffect(() => {
    if (maintenanceFolderSupported()) void maintenanceFolderStore.load().catch(setLoadError).finally(() => setLoading(false))
  }, [])
  const choose = useMutation({ mutationFn: async () => {
    await chooseMaintenanceFolder()
    setLoadError(null)
  } })
  return { root, choose, loadError, loading, supported: maintenanceFolderSupported() }
}
