const faultyErrorThreshold = 100;

export function summarizeConnectorOutcomes(outcomes = []) {
  let errors = 0;
  let successes = 0;
  for (const outcome of outcomes) {
    const count = Math.max(0, Number(outcome?.count) || 0);
    if (outcome?.outcome === 'error') errors += count;
    if (outcome?.outcome === 'ok') successes += count;
  }
  return { errors, successes, faulty: errors > faultyErrorThreshold && successes === 0 };
}
