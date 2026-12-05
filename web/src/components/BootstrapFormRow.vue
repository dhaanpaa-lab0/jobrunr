<script setup>

defineProps(
    {
      label: {
        type: String,
        required: false,
        default: ""
      },
    }
)
</script>

<template>
  <div class="row mb-3">
    <label class="col-sm-2 col-form-label">{{label}}</label>
    <div class="col-sm-10">
      <slot></slot>
    </div>
  </div>
</template>

<style scoped>

</style>