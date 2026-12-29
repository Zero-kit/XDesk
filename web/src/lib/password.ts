const maxPasswordBytes = 72;
const utf8 = new TextEncoder();

export function passwordTooLong(password: string): boolean {
  return utf8.encode(password).length > maxPasswordBytes;
}
