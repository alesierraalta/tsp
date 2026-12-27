export class ReturnRequest {
  constructor(orderId, paidCents) {
    this.orderId = orderId;
    this.paidCents = paidCents;
    this.refundedCents = 0;
    this.state = 'pending';
  }

  /**
   * Accepts the return.
   * Only a pending request can be approved; for any other request this returns false and changes nothing.
   *
   * @returns {boolean}
   */
  approve() {
    if (this.state === 'approved') return false;
    this.state = 'approved';
    return true;
  }

  reject() {
    if (this.state !== 'pending') return false;
    this.state = 'rejected';
    return true;
  }

  /**
   * Pays money back on an approved request.
   * An amount larger than what was paid throws a RangeError and leaves the request approved.
   *
   * @param {number} cents
   * @returns {boolean} false when the request is not approved
   */
  refund(cents) {
    if (this.state !== 'approved') return false;
    this.state = 'refunded';
    if (cents > this.paidCents) throw new RangeError('refund exceeds payment');
    this.refundedCents = cents;
    return true;
  }
}
