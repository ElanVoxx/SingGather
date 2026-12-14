<script setup lang="ts">
import { ref } from "vue";
const props = defineProps<{ csrf: string }>();
const dialog = ref<HTMLDialogElement>(),
  kind = ref<"export" | "restore">("export"),
  password = ref(""),
  passphrase = ref(""),
  repeat = ref(""),
  confirm = ref(""),
  busy = ref(false),
  error = ref(""),
  message = ref(""),
  file = ref<File>(),
  saved = ref(false);
type Summary = {
  created: string;
  servers: number;
  nodes: number;
  rules: number;
  public: number;
  secure: boolean;
  sharing: boolean;
  digest: string;
  current: string;
  rollback: string;
};
const summary = ref<Summary>();
function reset() {
  password.value =
    passphrase.value =
    repeat.value =
    confirm.value =
    error.value =
      "";
  file.value = undefined;
  summary.value = undefined;
  saved.value = false;
}
function open(action: "export" | "restore") {
  reset();
  kind.value = action;
  message.value = "";
  dialog.value?.showModal();
}
function download(blob: Blob, name: string) {
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = `singgather-${name}-${new Date().toISOString().slice(0, 19).replaceAll(":", "-")}.sgbackup`;
  document.body.append(a);
  a.click();
  a.remove();
  window.setTimeout(() => URL.revokeObjectURL(a.href), 30000);
}
function rollback() {
  if (!summary.value) return;
  const data = Uint8Array.from(atob(summary.value.rollback), (x) =>
    x.charCodeAt(0),
  );
  download(new Blob([data]), "before-restore");
  saved.value = true;
}
async function submit() {
  if (busy.value) return;
  busy.value = true;
  error.value = "";
  try {
    const action =
      kind.value === "export"
        ? "export"
        : summary.value
          ? "restore"
          : "preview";
    if (action === "export" && passphrase.value !== repeat.value)
      throw Error("两次备份密码不一致");
    if (action === "restore" && (!saved.value || confirm.value !== "RESTORE"))
      throw Error("请先下载当前备份，再输入 RESTORE");
    const data = new FormData();
    data.set("password", password.value);
    data.set("passphrase", passphrase.value);
    if (file.value) {
      if (file.value.size > 32 * 1024 * 1024) throw Error("最大支持 32 MiB");
      data.set("backup", file.value);
    }
    if (summary.value) {
      data.set("digest", summary.value.digest);
      data.set("current", summary.value.current);
      data.set("confirm", confirm.value);
    }
    const r = await fetch("./api/backup/" + action, {
      method: "POST",
      headers: { "X-CSRF-Token": props.csrf },
      body: data,
    });
    if (!r.ok) throw Error((await r.json()).error || "请求失败");
    if (action === "preview") {
      summary.value = await r.json();
      return;
    }
    if (action === "export") {
      download(await r.blob(), "backup");
      message.value = "已生成加密备份，请确认文件下载完成并妥善保存备份密码。";
    } else {
      if (!(await r.json()).saved) throw Error("请核对恢复结果");
      alert("恢复成功，请使用当前管理员密码重新登录。");
      location.replace("./");
    }
    dialog.value?.close();
  } catch (e: any) {
    error.value = e.message;
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="pad preferences backups">
    <h2>备份与恢复</h2>
    <p>
      加密备份下载到当前设备，VPS 不保留备份文件。包含服务器、节点、密钥、规则集和面板设置，不含管理员密码和监听端口。
    </p>
    <div class="actions">
      <button @click="open('export')">下载到本地</button
      ><button class="soft" @click="open('restore')">恢复备份</button>
    </div>
    <small role="status" v-if="message">{{ message }}</small>
  </section>
  <dialog ref="dialog" @close="reset" @cancel="busy && $event.preventDefault()">
    <button class="close" :disabled="busy" @click="dialog?.close()">×</button>
    <h2>
      {{
        kind === "export" ? "下载加密备份" : summary ? "确认恢复" : "恢复备份"
      }}
    </h2>
    <form @submit.prevent="submit">
      <p class="error" v-if="error">{{ error }}</p>
      <template v-if="!summary"
        ><label v-if="kind === 'restore'"
          >选择本地 .sgbackup 文件<input
            type="file"
            accept=".sgbackup"
            required
            @change="
              file = ($event.target as HTMLInputElement).files?.[0]
            " /></label
        ><label
          >当前管理员密码<input
            type="password"
            autocomplete="current-password"
            v-model="password"
            required /></label
        ><label
          >备份密码<input
            type="password"
            autocomplete="new-password"
            minlength="12"
            placeholder="至少 12 位"
            v-model="passphrase"
            required /></label
        ><label v-if="kind === 'export'"
          >确认备份密码<input
            type="password"
            autocomplete="new-password"
            v-model="repeat"
            required /></label
        ><small>{{
          kind === "export"
            ? "请另设备份密码，遗失后无法解密文件。"
            : "只接受面板导出的加密文件，预览不会更改数据。"
        }}</small></template
      >
      <template v-else
        ><p>{{ new Date(summary.created).toLocaleString() }}</p>
        <p class="notice">
          {{ summary.servers }} 台服务器 · {{ summary.nodes }} 个节点 ·
          {{ summary.rules }} 组规则<br />公开下载：{{
            summary.sharing ? `${summary.public} 组` : "关闭"
          }}
          · 仅 HTTPS Cookie：{{ summary.secure ? "开启" : "关闭" }}
        </p>
        <p>
          恢复会替换当前数据并重新同步节点。请先下载当前数据，使用本次输入的备份密码加密。
        </p>
        <div class="actions">
          <button type="button" class="soft" @click="rollback">
            下载恢复前备份</button
          ><button type="button" class="link" @click="reset">重新选择</button>
        </div>
        <label
          >确认备份已保存后输入 RESTORE<input
            v-model="confirm"
            autocomplete="off"
            required
            pattern="RESTORE" /></label
      ></template>
      <button
        :disabled="busy || (!!summary && (!saved || confirm !== 'RESTORE'))"
      >
        {{
          busy
            ? "处理中…"
            : kind === "export"
              ? "加密并下载"
              : summary
                ? "确认覆盖并恢复"
                : "校验并预览"
        }}
      </button>
    </form>
  </dialog>
</template>
<style scoped>
.backups h2 {
  margin-top: 0;
}
.actions {
  display: flex;
  gap: 10px;
  margin: 14px 0 6px;
}
p,
small {
  line-height: 1.65;
  color: #566379;
}
p.error {
  color: #aa3333;
}
</style>
