import { ReturnRequest } from './request.js';

export class ReturnDesk {
  constructor() {
    this.requests = new Map();
  }

  open(orderId, paidCents) {
    if (this.requests.has(orderId)) return this.requests.get(orderId);
    const request = new ReturnRequest(orderId, paidCents);
    this.requests.set(orderId, request);
    return request;
  }

  get(orderId) {
    return this.requests.get(orderId);
  }

  totalRefundedCents() {
    let total = 0;
    for (const request of this.requests.values()) total += request.refundedCents;
    return total;
  }
}
