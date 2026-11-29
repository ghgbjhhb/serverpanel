<template>
  <el-dialog
    :model-value="visible"
    title="重命名服务器"
    width="400px"
    :close-on-click-modal="false"
    @update:model-value="onVisibleChange"
  >
    <el-input
      v-model="name"
      maxlength="60"
      show-word-limit
      placeholder="服务器名称"
      aria-label="服务器名称"
      @keyup.enter="confirm"
    />
    <template #footer>
      <el-button size="small" :disabled="busy" @click="cancel">取消</el-button>
      <el-button type="primary" size="small" :loading="busy" @click="confirm">保存</el-button>
    </template>
  </el-dialog>
</template>
<script setup lang="ts">
import { ref, watch } from "vue";
import { ElMessage } from "element-plus";
import { api, errMsg } from "../api";

const props = defineProps<{
  visible: boolean;
  serverId: string;
  initialName: string;
}>();

const emit = defineEmits<{
  "update:visible": [value: boolean];
  saved: [newName: string];
}>();

const name = ref(props.initialName);
const busy = ref(false);

// 每次打开时用最新传入名称重置输入框。
watch(
  () => props.visible,
  (open) => {
    if (open) {
      name.value = props.initialName;
      busy.value = false;
    }
  }
);

function close() {
  emit("update:visible", false);
}

function cancel() {
  close();
}

function onVisibleChange(value: boolean) {
  if (!value) close();
}

async function confirm() {
  const trimmed = name.value.trim();
  if (!trimmed) {
    ElMessage.warning("名称不能为空");
    return;
  }
  if (!props.serverId) {
    ElMessage.error("服务器 ID 缺失");
    return;
  }
  busy.value = true;
  try {
    await api.patch(`/servers/${props.serverId}`, { name: trimmed });
    close();
    ElMessage.success("名称已修改");
    emit("saved", trimmed);
  } catch (e: unknown) {
    ElMessage.error(errMsg(e, "重命名失败"));
  } finally {
    busy.value = false;
  }
}
</script>
