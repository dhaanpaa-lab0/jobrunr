<script setup>
import { computed } from 'vue';

const props = defineProps({
  label: {
    type: String,
    required: true
  },
  modelValue: {
    type: [String, Number],
    default: ''
  },
  id: {
    type: String,
    default: () => `action-button-${Math.random().toString(36).substring(2, 9)}`
  },
  options: {
    type: Array,
    required: true
  },
  valueField: {
    type: String,
    default: 'value'
  },
  textField: {
    type: String,
    default: 'text'
  },
  variant: {
    type: String,
    default: 'primary'
  },
  size: {
    type: String,
    default: '' // '', 'sm', 'lg'
  },
  labelColClass: {
    type: String,
    default: 'col-sm-2 col-form-label'
  },
  inputColClass: {
    type: String,
    default: 'col-sm-10'
  }
});

const emit = defineEmits(['update:modelValue']);

const updateValue = (value) => {
  emit('update:modelValue', value);
};

const buttonClass = computed(() => {
  return `btn btn-${props.variant}${props.size ? ' btn-' + props.size : ''}`;
});

const isActive = (value) => {
  return props.modelValue === value;
};
</script>

<template>
  <div class="row mb-3">
    <label :id="id + '-label'" class="form-label" :class="labelColClass"></label>
    <div :class="inputColClass">
      <div class="btn-group" role="group" :aria-labelledby="id + '-label'">
        <button
          v-for="option in options"
          :key="typeof option === 'object' ? option[valueField] : option"
          type="button"
          :class="[buttonClass, isActive(typeof option === 'object' ? option[valueField] : option) ? 'active' : '']"
          @click="updateValue(typeof option === 'object' ? option[valueField] : option)"
        >
          {{ typeof option === 'object' ? option[textField] : option }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* Any additional custom styling can be added here */
</style>