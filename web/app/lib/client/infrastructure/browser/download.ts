export function downloadAccount(data: object) {
  const url = URL.createObjectURL(new Blob([JSON.stringify(data, null, 2)], { type: "application/json" }));
  const download = document.createElement("a");
  download.href = url;
  download.download = "account.json";
  download.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 10000);
}
