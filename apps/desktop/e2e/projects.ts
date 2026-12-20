import type { Project } from '@playwright/test';

// The two projects every suite runs. A test that measures time, a paint or
// latency budget or a bound in milliseconds, cannot share a loaded machine,
// so its title carries @timing (or @far, check-far's) and it runs in the
// timing project, one at a time. The Makefile runs each project as its own
// run, the timing one after the other (run-projects), since a dependency
// would run the whole parallel project ahead of any filtered run.
// projects.test.ts fails a spec that asserts such a bound untagged.

export const TIMED = /@timing|@far/;

export const PROJECTS: Project[] = [
  { name: 'parallel', grepInvert: TIMED },
  { name: 'timing', grep: TIMED, workers: 1 },
];

// An upper bound on a quantity in milliseconds, or a poll given a named bound
// as its whole timeout: the assertions a loaded machine fails. A spec that
// has one carries a timing tag.
export const TIME_BOUND = /toBeLessThan(OrEqual)?\([^)]*(Ms|_MS)\b|timeout: [A-Z_]+_MS\b(?! *[*+])/;
