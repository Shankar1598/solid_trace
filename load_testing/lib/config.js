
export const EVENT_STORE_URL = __ENV.EVENT_STORE_URL || 'http://localhost:4000';
export const RAILS_URL = __ENV.RAILS_URL || 'http://localhost:3000';

export const PROJECT_ID = __ENV.PROJECT_ID || '1';
export const PUBLIC_KEY = __ENV.PUBLIC_KEY || 'testkey123';

export const SCENARIO = __ENV.SCENARIO || 'single_issue';
export const MAX_VUS = parseInt(__ENV.MAX_VUS || '100', 10);
export const DURATION = __ENV.DURATION || '2m';
export const RAMP_UP = __ENV.RAMP_UP || '30s';
export const RAMP_DOWN = __ENV.RAMP_DOWN || '10s';

export const FINGERPRINT_INTERVALS = {
  single_issue: -1,
  per_1000: 1000,
  per_100: 100,
  per_event: 1,
};

export function validateScenario(scenario) {
  const validScenarios = Object.keys(FINGERPRINT_INTERVALS);
  if (!validScenarios.includes(scenario)) {
    throw new Error(
      `Invalid scenario: ${scenario}. Valid options: ${validScenarios.join(', ')}`
    );
  }
}

export function getStoreEndpoint() {
  return `${EVENT_STORE_URL}/api/${PROJECT_ID}/store`;
}

export function getAuthHeaders() {
  return {
    'Content-Type': 'application/json',
    'X-Sentry-Auth': `Sentry sentry_key=${PUBLIC_KEY}`,
  };
}
