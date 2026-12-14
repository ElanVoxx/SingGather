<script setup lang="ts">
type Dict = Record<string, any>;
defineProps<{
  panel: Dict;
  servers: Dict[];
  logs: Dict[];
  inspect: (id: string) => void;
}>();
const logHost = defineModel<string>("host", { required: true }),
  level = defineModel<string>("level", { required: true });
const emit = defineEmits(["retry"]);
</script>
<template>
  <section class="pad">
    <div class="row">
      <h2>面板日志</h2>
      <small>{{ panel.events.length }} / {{ panel.eventLimit }} 条</small>
    </div>
    <small
      >所有服务器合计仅在内存保留最近
      {{ panel.eventLimit }}
      条，超出后自动移除最早的记录，不按天清理。面板重启或恢复备份后清空。</small
    >
    <div class="logTools">
      <select v-model="logHost">
        <option value="">全部服务器</option>
        <option v-for="n in servers" :value="n.id">
          {{ n.name }}
        </option></select
      ><select v-model="level">
        <option value="">全部级别</option>
        <option value="error">错误</option>
        <option value="info">信息</option></select
      ><button v-if="logHost" @click="emit('retry')">重新下发</button
      ><button v-if="logHost" @click="inspect(logHost)">查看配置</button>
    </div>
    <div class="scroll">
      <table class="logTable">
        <tbody>
          <tr v-for="e in logs">
            <td>{{ new Date(e.at * 1000).toLocaleString() }}</td>
            <td>{{ e.name }}</td>
            <td>{{ e.level }}</td>
            <td>{{ e.message }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>
