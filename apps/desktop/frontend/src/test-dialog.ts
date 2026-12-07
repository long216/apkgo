// jsdom exposes the element but does not implement the native dialog methods.
export function mockNativeDialog() {
  const dialog = HTMLDialogElement.prototype;
  dialog.showModal ??= function () { this.open = true; };
  dialog.close ??= function () { this.open = false; };
}
