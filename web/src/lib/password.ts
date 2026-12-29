const utf8 = new TextEncoder();

export function passwordError(password: string, creating: boolean) {
  if (utf8.encode(password).length > 72) return "passwordTooLong";
  if (creating && Array.from(password).length < 15) return "passwordTooShort";
  return null;
}
