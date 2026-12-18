<template lang="pug">
.spinner.flex.justify-center.items-center(
  :class=`[
    thickness === "thin" ? "spinner-thin" : "spinner-default", speed
  ]`
	:style="{ borderColor: `${baseColor}`, borderTopColor: `${topColor}` }"
)
</template>

<script>
export default {
	props: {
		thickness: {
			type: String,
			default: "default"
		},
		baseColor: {
			type: String,
			default: "rgb(var(--murdr-border))"
		},
		speed: {
			type: String,
			default: "medium"
		},
		topColor: {
			type: String,
			default: "rgb(var(--murdr-teal))"
		}
	}
}
</script>

<style scoped>
.spinner{
  border-radius: 50%;
}

.speed-normal {
	animation: spin .75s linear infinite;
}

.spinner.slow {
	animation: spin 1.25s linear infinite;
}

.spinner.medium {
	animation: spin .75s linear infinite;
}

.spinner.fast {
	animation: spin .50s linear infinite;
}

.spinner.faster {
	animation: spin .4s linear infinite;
}

.spinner-default {
  border: 4px solid #CFD8DC;
  border-top: 4px solid #13C296;
}

.spinner-thin {
  border: 2px solid #CFD8DC;
  border-top: 2px solid #13C296;
}

@keyframes spin {
  0% { transform: rotate(0deg); }
  100% { transform: rotate(360deg); }
}
</style>
