<script setup lang="ts">

import {onMounted, ref, watch} from 'vue';

import BootstrapCard from "./BootstrapCard.vue";
import BootstrapInput from "./BootstrapInput.vue";
import BootstrapFormRow from "./BootstrapFormRow.vue";
import BootstrapFormButton from "./BootstrapFormButton.vue";
import {useWebSocket} from "@vueuse/core";
import BootstrapDropdown from "./BootstrapDropdown.vue";

// Page Vars
const messages = ref([]);
const serverIp = ref('')
const selectedToolName = ref('')
const availableTools = ref({})
const selectedTool = ref({})
const toolArgs = ref({})
onMounted(async () => {
  const availableToolsResponse = await fetch('/api/available_tools')
  availableTools.value = await availableToolsResponse.json()
})

watch(selectedToolName, async (newTooName) => {
  let selectedToolResponse = await fetch('/api/selected_tool/'+newTooName)
  selectedTool.value = await selectedToolResponse.json()
})
const {status, data, send, open, close} = useWebSocket('/api/ws_text', {
  autoReconnect: {
    retries: 3,
    delay: 1000,
    onFailed() {
      alert('Failed to connect WebSocket after 3 retries')
    },

  },
  onMessage(ws, message) {
    let messageLine = message.data.trim().split("|").pop()
    messages.value.push(messageLine)
  }
})



const runTest = () => {
  messages.value = [
      "Running test..."
  ]
  send(`${selectedToolName.value}|${JSON.stringify(toolArgs.value)}`);
}
</script>

<template>
  <BootstrapCard title="Tool Runner">
    <form>
      <BootstrapDropdown :options="Object.entries(availableTools).map(([value, text]) => ({value, text}))" label="Tool"
                         v-model="selectedToolName"/>
      <template v-for="param in selectedTool.tool_parameters" :key="param.param_name">
        <BootstrapInput v-if="Object.keys(param.param_options).length === 0"
                        :label="param.param_label"
                        v-model="toolArgs[param.param_name]"/>
        <BootstrapDropdown v-else
                           :label="param.param_label"
                           :options="Object.entries(param.param_options).map(([value, text]) => ({value, text}))"
                           v-model="toolArgs[param.param_name]"/>
      </template>

      <BootstrapFormRow>
        <BootstrapFormButton label="Run Test" @click="args => runTest()"/>
      </BootstrapFormRow>

    </form>
  </BootstrapCard>
  <BootstrapCard title="Test Results">
  
    <pre>{{ messages.join("\n") }}</pre>
  </BootstrapCard>
</template>

<style scoped>

</style>