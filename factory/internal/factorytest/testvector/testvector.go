// Package testvector names the environment variable that gives the tests
// and the flow stack the real Vector program. It is a package of its own
// because the wrapper's internal tests cannot import factorytest, which
// imports the wrapper.
package testvector

// Env names the real Vector program (the version of the agent VM image).
// With none, the tests that run it skip, and the flow stack's wrappers
// start no Vector.
const Env = "FACTORYTEST_VECTOR"
