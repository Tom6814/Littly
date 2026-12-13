<script setup lang="ts">
import { onMounted } from 'vue'
import { applyTheme, themeMode } from '@/composables/useSession'
import EvidenceDrawer from '@/components/EvidenceDrawer.vue'
import TokenDialog from '@/components/TokenDialog.vue'

onMounted(() => {
  applyTheme(themeMode.value)
})
</script>

<template>
  <RouterView />
  <EvidenceDrawer />
  <TokenDialog />
</template>
