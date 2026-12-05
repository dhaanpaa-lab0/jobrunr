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
    default: () => `input-${Math.random().toString(36).substring(2, 9)}`
  },
  placeholder: {
    type: String,
    default: ''
  },
  type: {
    type: String,
    default: 'text'
  },
  required: {
    type: Boolean,
    default: false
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
      <input 
        :type="type" 
        class="form-control" 
        :id="id" 
        :placeholder="placeholder"
        :value="modelValue"
        @input="updateValue"
        :required="required"
      />
    </div>
  </div>
</template>

<style scoped>
/* Any additional custom styling can be added here */
</style>