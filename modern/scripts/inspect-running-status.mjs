const listenAddress = process.env.HAKUNEKO_ADDR ?? '127.0.0.1:4077';
const response = await fetch(`http://${listenAddress}/api/status`);
if (!response.ok) {
  throw new Error(`HakuNeko returned HTTP ${response.status} from /api/status`);
}
const status = await response.json();
console.log(JSON.stringify({
  app: status.app,
  database: status.database,
  databaseMode: status.databaseMode,
  bookmarks: status.bookmarks?.bookmarks,
  downloadedChapters: status.bookmarks?.downloadedChapters,
  scan: status.scan,
  scannerAvailable: status.scannerAvailable,
  scannerCoverage: status.scannerCoverage,
  scannerMessage: status.scannerMessage,
  downloadDirectory: status.downloadDirectory,
}, null, 2));
