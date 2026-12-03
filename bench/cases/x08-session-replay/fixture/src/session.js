export class Session {
  constructor() {
    this.state = 'ready';
    this.parts = new Set();
  }

  start() {
    if (this.state !== 'ready') return false;
    this.state = 'uploading';
    return true;
  }

  recordPart(id) {
    if (this.state !== 'uploading') return false;
    this.parts.add(id);
    return true;
  }

  pause() {
    if (this.state !== 'uploading') return false;
    this.state = 'paused';
    return true;
  }

  resume() {
    if (this.state !== 'paused') return false;
    this.state = 'uploading';
    return true;
  }

  complete(required) {
    if (this.state !== 'uploading' || this.parts.size < required) return false;
    this.state = 'completed';
    return true;
  }
}
