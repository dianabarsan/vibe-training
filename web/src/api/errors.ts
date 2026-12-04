/** The server answered 401: the session ended or was never valid. */
export class UnauthorizedError extends Error {
  constructor(path: string) {
    super(`${path}: unauthorized`);
    this.name = "UnauthorizedError";
  }
}
