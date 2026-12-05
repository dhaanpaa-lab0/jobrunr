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
    default: () => `dropdown-${Math.random().toString(36).substring(2, 9)}`
  },
  placeholder: {
    type: String,
    default: 'Select an option'
  },
  required: {
    type: Boolean,
    default: false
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

const updateValue = (event) => {
  emit('update:modelValue', event.target.value);
};

const inputValue = computed({
  get: () => props.modelValue,
  set: (value) => emit('update:modelValue', value)
});
</script>

<template>
  <div class="row mb-3">
    <label :for="id" class="form-label" :class="labelColClass">{{ label }}</label>
    <div :class="inputColClass">
      <select 
        class="form-select" 
        :id="id" 
        :value="modelValue"
        @change="updateValue"
        :required="required"
      >
        <option value="" disabled selected v-if="placeholder">{{ placeholder }}</option>
        <option 
          v-for="option in options" 
          :key="typeof option === 'object' ? option[valueField] : option" 
          :value="typeof option === 'object' ? option[valueField] : option"
        >
          {{ typeof option === 'object' ? option[textField] : option }}
        </option>
      </select>
    </div>
  </div>
</template>

<style scoped>
/* Any additional custom styling can be added here */
</style>