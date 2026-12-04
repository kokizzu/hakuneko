import fs from 'node:fs';
import path from 'node:path';

const roots = [
    '/home/kyz/.config/hakuneko-desktop',
    '/home/kyz/.config/hakuneko',
    '/home/kyz/.local/share/hakuneko-desktop',
    '/home/kyz/.local/share/hakuneko',
    '/usr/lib/hakuneko-desktop/userdata',
    '/usr/lib/hakuneko-desktop',
    '/home/kyz/go/src/hakuneko/userdata',
    '/home/kyz/go/src/hakuneko/modern/userdata'
];
const skipDirectories = new Set(['.git', 'build', 'cache', 'node_modules', 'resources']);
const inspected = new Set();

function findHakuNekoFiles(directory, depth = 0) {
    if (depth > 3 || !fs.existsSync(directory)) return;
    let entries;
    try {
        entries = fs.readdirSync(directory, { withFileTypes: true });
    } catch {
        return;
    }
    for (const entry of entries) {
        const fullPath = path.join(directory, entry.name);
        if (entry.isFile() && /^hakuneko\.(bookmarks|settings)$/i.test(entry.name)) inspected.add(fullPath);
        else if (entry.isDirectory() && !skipDirectories.has(entry.name)) findHakuNekoFiles(fullPath, depth + 1);
    }
}

for (const root of roots) findHakuNekoFiles(root);

if (inspected.size === 0) {
    process.stdout.write('No HakuNeko data files found in configured candidate directories.\n');
    process.exit(0);
}

for (const file of [...inspected].sort()) {
    const stat = fs.statSync(file);
    process.stdout.write(`${file} (${stat.size} bytes)\n`);
    if (file.toLowerCase().endsWith('.settings')) {
        try {
            const settings = JSON.parse(fs.readFileSync(file, 'utf8'));
            const printBookmarkDirectory = (value, prefix = '') => {
                if (!value || typeof value !== 'object') return;
                for (const [key, child] of Object.entries(value)) {
                    const address = prefix ? `${prefix}.${key}` : key;
                    if (/bookmark.*directory/i.test(key)) {
                        process.stdout.write(`  ${address}: ${JSON.stringify(child?.value ?? child)}\n`);
                    }
                    printBookmarkDirectory(child, address);
                }
            };
            printBookmarkDirectory(settings);
        } catch (error) {
            process.stdout.write(`  Could not parse settings JSON: ${error.message}\n`);
        }
        continue;
    }
    try {
        const rows = JSON.parse(fs.readFileSync(file, 'utf8'));
        if (!Array.isArray(rows)) {
            process.stdout.write('  JSON root is not an array\n');
            continue;
        }
        const unique = new Set(rows.map(row => `${row?.key?.connector ?? ''}\0${row?.key?.manga ?? ''}`));
        process.stdout.write(`  ${rows.length} rows; ${unique.size} unique connector/manga keys\n`);
        const connectorCounts = new Map();
        for (const row of rows) {
            const connector = String(row?.key?.connector ?? '(missing)');
            connectorCounts.set(connector, (connectorCounts.get(connector) ?? 0) + 1);
        }
        for (const [connector, count] of [...connectorCounts].sort(([a], [b]) => a.localeCompare(b))) {
            process.stdout.write(`  ${connector}: ${count}\n`);
        }
    } catch (error) {
        process.stdout.write(`  Could not parse bookmarks JSON: ${error.message}\n`);
    }
}
