<template>
  <el-select
    :model-value="modelValue"
    :placeholder="placeholder ?? '请选择服务器'"
    :style="{ width }"
    :disabled="disabled"
    :clearable="clearable"
    filterable
    :aria-label="placeholder ?? '服务器'"
    @update:model-value="onUpdate"
    @change="onChange"
  >
    <el-option
      v-for="s in visibleServers"
      :key="s.id"
      :label="s.name || s.hostname || s.id"
      :value="s.id"
    >
      <div class="srv-opt">
        <span class="st-dot-mini" :class="s.status === 'online' ? 'ok' : 'bad'"></span>
        <span>{{ s.name || s.hostname || s.id }}</span>
        <span class="opt-ip muted mono">{{ serverAddress(s) }}</span>
      </div>
    </el-option>
  </el-select>
</template>
<script setup lang="ts">
import { computed } from "vue";
import { useServers } from "../composables/useServers";
import type { Server } from "../api";
import { serverAddress } from "../utils/serverAddress";

const props = withDefaults(
  defineProps<{
    modelValue: string;
    placeholder?: string;
    width?: string;
    filter?: (s: Server) => boolean;
    disabled?: boolean;
    clearable?: boolean;
  }>(),
  {
    placeholder: "请选择服务器",
    width: "240px",
    disabled: false,
    clearable: false
  }
);

const emit = defineEmits<{
  "update:modelValue": [value: string];
  change: [value: string];
}>();

// 复用 useServers 的全局缓存，不额外请求 /servers。
const { servers } = useServers();
const visibleServers = computed(() =>
  props.filter ? servers.value.filter(props.filter) : servers.value
);

function onUpdate(value: string) {
  emit("update:modelValue", value);
}

function onChange(value: string) {
  emit("change", value);
}
</script>
<style scoped>
.srv-opt {
  display: flex;
  align-items: center;
  gap: 8px;
}
.st-dot-mini {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  display: inline-block;
  flex-shrink: 0;
}
.st-dot-mini.ok { background: var(--ok); }
.st-dot-mini.bad { background: var(--bad); }
.opt-ip { margin-left: auto; font-size: 11px; }
</style>
