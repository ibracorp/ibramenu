// A small writer of PDF files, for reports that are only text. It uses the
// two fonts that every PDF reader has, so nothing is fetched or embedded.

/** One line of a document. Long lines are wrapped. */
export interface PdfLine {
  text: string;
  /** In points. 10 if left out. */
  size?: number;
  bold?: boolean;
  /** Red, green and blue from 0 to 1. Black if left out. */
  color?: [number, number, number];
  /** Points to move right. */
  indent?: number;
  /** Points of room above the line. */
  above?: number;
}

// A4, in points.
const width = 595;
const height = 842;
const margin = 50;

// How wide Helvetica's letters are, in thousandths of the size, from the space to the tilde.
const widths = [
  278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278, 556, 556, 556, 556, 556, 556, 556, 556, 556, 556,
  278, 278, 584, 584, 584, 556, 1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778, 667, 778, 722, 667,
  611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556, 333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833,
  556, 556, 556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
];

// The signs outside Latin-1 that these fonts can still write, and their places in the encoding.
const extra: Record<string, number> = {
  "€": 128, "‚": 130, "„": 132, "…": 133, "‘": 145, "’": 146, "“": 147, "”": 148, "•": 149, "–": 150, "—": 151, "™": 153,
};

/** Turns text into the bytes these fonts know. A sign they cannot write becomes a question mark. */
function encode(text: string): string {
  let out = "";
  for (const sign of text) {
    const code = sign.codePointAt(0)!;
    if (code >= 32 && code <= 126) out += sign;
    else if (code >= 160 && code <= 255) out += String.fromCharCode(code);
    else if (extra[sign]) out += String.fromCharCode(extra[sign]);
    else if (code === 9) out += " ";
    else out += "?";
  }
  return out;
}

/** How wide encoded text is, in points. It errs on the wide side, so a line never leaves the page. */
function measure(text: string, size: number, bold: boolean): number {
  let total = 0;
  for (let i = 0; i < text.length; i++) total += widths[text.charCodeAt(i) - 32] ?? 600;
  return (total / 1000) * size * (bold ? 1.1 : 1);
}

/** Breaks encoded text into lines that fit. A word longer than a line is cut. */
function wrap(text: string, size: number, bold: boolean, room: number): string[] {
  const lines: string[] = [];
  let line = "";
  for (let word of text.split(" ")) {
    while (measure(word, size, bold) > room) {
      if (line) lines.push(line);
      line = "";
      let cut = word.length - 1;
      while (cut > 1 && measure(word.slice(0, cut), size, bold) > room) cut--;
      lines.push(word.slice(0, cut));
      word = word.slice(cut);
    }
    const longer = line ? `${line} ${word}` : word;
    if (measure(longer, size, bold) > room && line) {
      lines.push(line);
      line = word;
    } else {
      line = longer;
    }
  }
  lines.push(line);
  return lines;
}

const escaped = (text: string) => text.replace(/[\\()]/g, (sign) => `\\${sign}`);
const number = (value: number) => String(Math.round(value * 100) / 100);

/** Writes the lines as a PDF file on A4 pages, with the footer and the page number under each. */
export function writePdf(title: string, lines: PdfLine[], footer: string): Uint8Array {
  const pages: string[][] = [[]];
  let y = height - margin;
  for (const line of lines) {
    const size = line.size ?? 10;
    const bold = line.bold ?? false;
    const indent = line.indent ?? 0;
    const [red, green, blue] = line.color ?? [0, 0, 0];
    y -= line.above ?? 0;
    for (const part of wrap(encode(line.text), size, bold, width - 2 * margin - indent)) {
      const step = size * 1.4;
      // A heading is not left alone at the foot of a page.
      if (y - step - (bold ? 2 * step : 0) < margin + 20) {
        pages.push([]);
        y = height - margin;
      }
      y -= step;
      pages[pages.length - 1]!.push(
        `BT /${bold ? "F2" : "F1"} ${size} Tf ${number(red)} ${number(green)} ${number(blue)} rg ${margin + indent} ${number(y)} Td (${escaped(part)}) Tj ET`,
      );
    }
  }

  // Objects 1 to 4 are the catalogue, the list of pages and the two fonts. Each page then takes two.
  const objects: string[] = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    `<< /Type /Pages /Count ${pages.length} /Kids [${pages.map((_, page) => `${5 + page * 2} 0 R`).join(" ")}] >>`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding >>",
  ];
  pages.forEach((page, index) => {
    const foot = encode(`${footer}  ·  Page ${index + 1} of ${pages.length}`);
    const content = [...page, `BT /F1 8 Tf 0.4 0.4 0.4 rg ${margin} ${margin - 10} Td (${escaped(foot)}) Tj ET`].join("\n");
    objects.push(
      `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 ${width} ${height}] /Resources << /Font << /F1 3 0 R /F2 4 0 R >> >> /Contents ${6 + index * 2} 0 R >>`,
      `<< /Length ${content.length} >>\nstream\n${content}\nendstream`,
    );
  });
  objects.push(`<< /Title (${escaped(encode(title))}) /Producer (IBRAMENU) >>`);

  let file = "%PDF-1.4\n%\xE2\xE3\xCF\xD3\n";
  const places: number[] = [];
  objects.forEach((object, index) => {
    places.push(file.length);
    file += `${index + 1} 0 obj\n${object}\nendobj\n`;
  });
  const table = file.length;
  file += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n`;
  for (const place of places) file += `${String(place).padStart(10, "0")} 00000 n \n`;
  file += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R /Info ${objects.length} 0 R >>\nstartxref\n${table}\n%%EOF\n`;

  // Every sign in the file is one byte by now.
  const bytes = new Uint8Array(file.length);
  for (let i = 0; i < file.length; i++) bytes[i] = file.charCodeAt(i);
  return bytes;
}
