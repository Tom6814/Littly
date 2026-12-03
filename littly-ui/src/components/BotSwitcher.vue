<script setup lang="ts">
/** One persona per instance: display its identity without a fake selector. */
import { computed, onMounted } from 'vue'
import { Button } from '@felinic/ui'
import { Bot } from 'lucide-vue-next'
import { useBots } from '@/stores/bots'

const props = withDefaults(defineProps<{ collapsed?: boolean }>(), { collapsed: false })
const bots = useBots()
const name = computed(() => bots.currentBot.value?.name || (bots.state.loading ? '加载中…' : '角色未就绪'))
onMounted(() => { void bots.bootstrap() })
</script>

<template>
  <div class="px-2 pb-1" role="status" :aria-label="`当前实例角色：${name}`">
    <p v-if="!props.collapsed" class="px-2 pb-1 text-caption text-muted-foreground">此实例的她</p>
    <Bot v-if="props.collapsed" aria-hidden="true" />
    <p v-else class="px-2 text-control font-medium text-foreground">{{ name }}</p>
    <Button v-if="bots.state.error && !props.collapsed" variant="ghost" size="sm" @click="bots.refresh">重试加载角色</Button>
  </div>
</template>
