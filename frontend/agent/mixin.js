import dayjs from "dayjs"

// The global helpers the agents app pages call as this.$xxx. main.js
// registers this object with app.mixin().

export const $formatDate = function (date, format) {
	if (!date) { return "" }
	return dayjs(date).format(format)
}

export const $formatNumber = function (number) {
	if (!number) { return "" }
	return new Intl.NumberFormat("en-us").format(number)
}

export const $timeAgo = function (date) {
	const now = dayjs()
	const suppliedDate = dayjs(date)

	const minuteDiff = now.diff(suppliedDate, "minute")
	const hourDiff = now.diff(suppliedDate, "hour")
	const dayDiff = now.diff(suppliedDate, "day")
	const weekDiff = now.diff(suppliedDate, "week")
	const monthDiff = now.diff(suppliedDate, "month")

	if (minuteDiff < 1) {
		return "now"
	} else if (minuteDiff < 60) {
		return minuteDiff + " minutes ago"
	} else if (hourDiff < 24) {
		return "today"
	} else if (dayDiff < 7) {
		return dayDiff + " days ago"
	} else if (weekDiff < 4) {
		return weekDiff + " weeks ago"
	} else {
		return monthDiff + " months ago"
	}
}

export const $wait = async function (waitTime) {
	return new Promise((resolve) => {
		setTimeout(() => {
			resolve()
		}, waitTime)
	})
}

export default {
	methods: {
		$formatDate,
		$formatNumber,
		$timeAgo,
		$wait
	}
}
