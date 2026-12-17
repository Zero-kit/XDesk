export class StreamRetry {
  private timer: ReturnType<typeof setTimeout> | undefined;
  private delay = 3000;

  schedule(retry: () => void) {
    if (this.timer !== undefined) return;
    this.timer = setTimeout(() => {
      this.timer = undefined;
      this.delay = Math.min(30000, this.delay * 2);
      retry();
    }, this.delay);
  }

  cancel() {
    clearTimeout(this.timer);
    this.timer = undefined;
  }

  reset() {
    this.cancel();
    this.delay = 3000;
  }
}
