// One read per iteration. Only use against a private copy of the review server.
import http from 'k6/http';
import { check } from 'k6';

const origin = __ENV.REVIEW_ORIGIN || 'http://127.0.0.1:8092';
const route = __ENV.REVIEW_ROUTE || '/products/2';
const rate = Number(__ENV.REVIEW_RATE || 100);
const seconds = Number(__ENV.REVIEW_SECONDS || 30);
const list = [
  { id: '1', name: 'Morning Assam', cents: 1200 },
  { id: '2', name: 'Jasmine Mist', cents: 1450 },
  { id: '3', name: 'Amber Rooibos', cents: 1050 },
];
if (!['/products', '/products/2'].includes(route)) throw Error('Choose /products or /products/2');
if (!Number.isInteger(rate) || rate < 1 || !Number.isInteger(seconds) || seconds < 1)
  throw Error('Rate and duration must be positive integers');
const expected = JSON.stringify(route === '/products' ? list : list[1]);

export const options = {
  scenarios: {
    catalog: {
      executor: 'constant-arrival-rate', rate, timeUnit: '1s',
      duration: seconds + 's', preAllocatedVUs: 16, maxVUs: 64, gracefulStop: '6s',
    },
  },
  maxRedirects: 0,
  summaryTrendStats: ['med', 'p(95)', 'p(99)', 'max'],
  thresholds: {
    http_req_failed: ['rate==0'],
    checks: ['rate==1'],
    dropped_iterations: ['count==0'],
    http_reqs: ['count>0'],
  },
};

export default function () {
  const response = http.get(origin + route, { timeout: '5s', headers: { Accept: 'application/json' } });
  check(response, {
    '200 with exact catalog JSON': r => r.status === 200 &&
      (r.headers['Content-Type'] || '').startsWith('application/json') && r.body === expected,
  });
}
