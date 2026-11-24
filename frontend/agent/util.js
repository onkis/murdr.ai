/**
 * Async Wrap turns a promise into an [err, result] tuple so callers can use
 * await without a try/catch block.
 *
 * Inspired by https://github.com/scopsy/await-to-js/blob/master/src/await-to-js.ts
 *
 * @param {Promise} promise
 */
export function aw (promise) {
	return promise
		.then(function asyncWrapThen (data) {
			return [null, data]
		})
		.catch(function asyncWrapError (err) {
			return [err, null]
		})
}
