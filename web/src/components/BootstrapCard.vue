<script setup>
defineProps({
  title: {
    type: String,
    default: ''
  },
  headerClass: {
    type: String,
    default: ''
  },
  bodyClass: {
    type: String,
    default: ''
  },
  cardClass: {
    type: String,
    default: ''
  }
})
</script>

<template>
  <div class="card m-4" :class="cardClass">
    <!-- Card header with slot -->
    <div v-if="$slots.header || title" class="card-header" :class="headerClass">
      <slot name="header">
        {{ title }}
      </slot>
    </div>
    
    <!-- Card body with slot -->
    <div class="card-body" :class="bodyClass">
      <slot>
        <!-- Default content if no slot content provided -->
        No content provided
      </slot>
    </div>
  </div>
</template>

<style scoped>
/* Any additional custom styling can be added here */
</style>