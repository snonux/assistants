// cpuMs is the processor time a function takes, for the tests that hostile
// text is handled in time. The clock on the wall also counts the wait for a
// processor, so on a busy machine those tests failed with nothing wrong.
export function cpuMs(work) {
	const start = process.cpuUsage();
	work();
	const { user, system } = process.cpuUsage(start);
	return (user + system) / 1000;
}
