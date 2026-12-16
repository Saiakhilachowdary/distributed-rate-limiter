// Load test: run with  k6 run loadtest/k6.js
// Sends traffic to both replicas with the same API key, so every request
// draws from one shared bucket.
import http from 'k6/http';
import { check } from 'k6';
import { Counter } from 'k6/metrics';

const allowed = new Counter('requests_allowed');
const limited = new Counter('requests_limited');

export const options = {
  scenarios: {
    steady: {
      executor: 'constant-arrival-rate',
      rate: 200,            // requests per second
      timeUnit: '1s',
      duration: '30s',
      preAllocatedVUs: 50,
    },
  },
  thresholds: {
    http_req_duration: ['p(95)<50'], // 95% of requests under 50 ms
  },
};

const targets = ['http://localhost:8081', 'http://localhost:8082'];

export default function () {
  const url = `${targets[__ITER % targets.length]}/api/hello`;
  const res = http.get(url, { headers: { 'X-API-Key': 'load-test-client' } });

  check(res, { 'status is 200 or 429': (r) => r.status === 200 || r.status === 429 });
  if (res.status === 200) allowed.add(1);
  if (res.status === 429) limited.add(1);
}
