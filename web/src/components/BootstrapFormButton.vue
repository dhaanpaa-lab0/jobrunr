<script setup>
defineProps(
    {
      label: {
        type: String,
        required: true,
        default: ""
      },
    }
)
defineEmits(['click'])
</script>

<template>

    <button type="button" @click="$emit('click')" class="btn btn-primary m-1">{{label}}</button>


</template>

<style scoped>

</style>