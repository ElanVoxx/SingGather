<script setup lang="ts">
type Dict = Record<string, any>;
const origin = location.origin;
defineProps<{
  panel: Dict;
  copy: (v: string) => void;
  rule: (item: Dict) => void;
  eraseRule: (item: Dict) => void;
}>();
</script>
<template>
  <section class="pad">
    <h2>域名、IP 与 CIDR</h2>
    <div class="scroll">
      <table>
        <tbody>
          <tr v-for="r in panel.rules" :key="r.name">
            <td>{{ r.name }}</td>
            <td>{{ r.domains.length }} 条</td>
            <td>{{ r.public && panel.prefs.sharing ? "公开" : "私有" }}</td>
            <td>
              <template v-if="r.public && panel.prefs.sharing"
                ><a class="link" download :href="'/share/' + r.name + '.srs'"
                  >下载</a
                ><button
                  class="link"
                  @click="copy(origin + '/share/' + r.name + '.srs')"
                >
                  复制链接
                </button></template
              ><button class="link" @click="rule(r)">编辑</button
              ><button class="danger" @click="eraseRule(r)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p class="empty" v-if="!panel.rules.length">还没有规则集</p>
  </section>
</template>
