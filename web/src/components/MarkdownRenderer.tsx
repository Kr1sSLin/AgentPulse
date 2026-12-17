import React, { useState } from 'react';
import { Check, Copy } from 'lucide-react';
import type { KBCitation } from '@shared/contracts';
import { copyToClipboard } from '@/lib/format';

export interface MarkdownRendererProps {
  content: string;
  citations?: KBCitation[];
  activeCitationIndex?: number | null;
  onCitationClick?: (index: number) => void;
  className?: string;
}

export type InlineSegment =
  | { type: 'text'; value: string }
  | { type: 'citation'; index: number };

export function splitCitationTokens(text: string): InlineSegment[] {
  const result: InlineSegment[] = [];
  const regex = /\[(\d{1,3})\]/g;
  let lastIdx = 0;
  let match: RegExpExecArray | null = regex.exec(text);

  while (match !== null) {
    if (match.index > lastIdx) {
      result.push({ type: 'text', value: text.slice(lastIdx, match.index) });
    }
    const num = Number(match[1]);
    if (num > 0) {
      result.push({ type: 'citation', index: num });
    } else {
      result.push({ type: 'text', value: match[0] });
    }
    lastIdx = match.index + match[0].length;
    match = regex.exec(text);
  }
  if (lastIdx < text.length) {
    result.push({ type: 'text', value: text.slice(lastIdx) });
  }
  return result;
}

const CODE_KEYWORDS = new Set([
  'const', 'let', 'var', 'function', 'return', 'if', 'else', 'for', 'while', 'switch', 'case',
  'break', 'continue', 'import', 'export', 'from', 'default', 'async', 'await', 'try', 'catch',
  'finally', 'throw', 'new', 'class', 'extends', 'interface', 'type', 'enum', 'true', 'false',
  'null', 'undefined', 'package', 'func', 'struct', 'go', 'defer', 'chan', 'select', 'range',
  'map', 'nil', 'err', 'def', 'None', 'True', 'False', 'SELECT', 'FROM', 'WHERE', 'INSERT',
  'UPDATE', 'DELETE', 'JOIN', 'ORDER', 'GROUP', 'BY', 'LIMIT', 'CREATE', 'TABLE', 'INDEX',
]);

function highlightCodeLine(line: string, lineKey: string): React.ReactNode {
  // Comments
  const trimmed = line.trim();
  if (trimmed.startsWith('//') || trimmed.startsWith('#') || trimmed.startsWith('--')) {
    return <span className="text-slate-500 italic">{line}</span>;
  }

  const tokenRegex = /("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|`(?:\\.|[^`\\])*`|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b)/g;
  const parts: React.ReactNode[] = [];
  let last = 0;
  let m: RegExpExecArray | null = tokenRegex.exec(line);
  let idx = 0;

  while (m !== null) {
    if (m.index > last) {
      parts.push(line.slice(last, m.index));
    }
    const tok = m[0];
    if (tok.startsWith('"') || tok.startsWith("'") || tok.startsWith('`')) {
      parts.push(
        <span key={`${lineKey}-${idx}`} className="text-emerald-400">
          {tok}
        </span>,
      );
    } else if (/^\d/.test(tok)) {
      parts.push(
        <span key={`${lineKey}-${idx}`} className="text-amber-300">
          {tok}
        </span>,
      );
    } else if (CODE_KEYWORDS.has(tok)) {
      parts.push(
        <span key={`${lineKey}-${idx}`} className="text-sky-400 font-medium">
          {tok}
        </span>,
      );
    } else {
      parts.push(tok);
    }
    last = m.index + tok.length;
    idx += 1;
    m = tokenRegex.exec(line);
  }
  if (last < line.length) {
    parts.push(line.slice(last));
  }
  return parts.length ? parts : '\u00a0';
}

const CodeBlock: React.FC<{ language: string; code: string }> = ({ language, code }) => {
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    if (await copyToClipboard(code)) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    }
  };

  const lines = code.split('\n');
  return (
    <div className="my-2.5 overflow-hidden rounded-lg border border-slate-700/80 bg-[#0b1120] text-slate-100">
      <div className="flex items-center justify-between border-b border-slate-800 bg-slate-900/90 px-3 py-1.5 text-[11px] text-slate-400">
        <span className="font-mono uppercase tracking-wider">{language || 'code'}</span>
        <button
          type="button"
          onClick={handleCopy}
          className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-slate-300 transition hover:bg-slate-800 hover:text-white"
        >
          {copied ? <Check className="h-3 w-3 text-emerald-400" /> : <Copy className="h-3 w-3" />}
          <span>{copied ? '已复制' : '复制'}</span>
        </button>
      </div>
      <pre className="overflow-x-auto p-3 font-mono text-xs leading-relaxed">
        <code>
          {lines.map((line, i) => (
            <div key={i} className="whitespace-pre">
              {highlightCodeLine(line, String(i))}
            </div>
          ))}
        </code>
      </pre>
    </div>
  );
};

interface InlineContext {
  citationMap: Map<number, KBCitation>;
  activeCitationIndex?: number | null;
  onCitationClick?: (index: number) => void;
  enableCitations: boolean;
}

function renderInline(text: string, ctx: InlineContext, keyPrefix: string): React.ReactNode[] {
  // Handle inline code, links, bold, italic, strikethrough sequentially
  const pattern =
    /(`[^`\n]+`|\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)|\*\*([^*\n]+)\*\*|~~([^~\n]+)~~|\*([^*\n]+)\*)/g;
  const nodes: React.ReactNode[] = [];
  let lastIdx = 0;
  let match: RegExpExecArray | null = pattern.exec(text);
  let partIdx = 0;

  const pushPlainText = (plain: string) => {
    if (!plain) return;
    if (!ctx.enableCitations) {
      nodes.push(plain);
      return;
    }
    const segs = splitCitationTokens(plain);
    for (const seg of segs) {
      if (seg.type === 'text') {
        nodes.push(seg.value);
      } else {
        const cite = ctx.citationMap.get(seg.index);
        const isActive = ctx.activeCitationIndex === seg.index;
        nodes.push(
          <button
            key={`${keyPrefix}-cite-${partIdx++}`}
            type="button"
            data-citation-index={seg.index}
            onClick={() => ctx.onCitationClick?.(seg.index)}
            title={cite ? `[${seg.index}] ${cite.title}` : `引用 [${seg.index}]`}
            className={`mx-0.5 inline-flex items-center rounded px-1.5 py-0.5 font-mono text-[11px] font-semibold align-baseline transition ${
              isActive
                ? 'bg-sky-500 text-white ring-2 ring-sky-400/50'
                : 'bg-sky-500/15 text-sky-600 hover:bg-sky-500 hover:text-white dark:text-sky-300 dark:hover:text-white'
            }`}
          >
            [{seg.index}]
          </button>,
        );
      }
    }
  };

  while (match !== null) {
    if (match.index > lastIdx) {
      pushPlainText(text.slice(lastIdx, match.index));
    }
    const full = match[0];
    const k = `${keyPrefix}-${partIdx++}`;

    if (full.startsWith('`')) {
      nodes.push(
        <code
          key={k}
          className="rounded bg-slate-200/80 px-1.5 py-0.5 font-mono text-[0.85em] text-rose-600 dark:bg-slate-800 dark:text-sky-300"
        >
          {full.slice(1, -1)}
        </code>,
      );
    } else if (match[2] && match[3]) {
      nodes.push(
        <a
          key={k}
          href={match[3]}
          target="_blank"
          rel="noopener noreferrer"
          className="text-sky-600 underline decoration-sky-500/40 underline-offset-2 hover:text-sky-500 dark:text-sky-400"
        >
          {match[2]}
        </a>,
      );
    } else if (match[4]) {
      nodes.push(
        <strong key={k} className="font-semibold text-slate-900 dark:text-white">
          {renderInline(match[4], ctx, `${k}-b`)}
        </strong>,
      );
    } else if (match[5]) {
      nodes.push(
        <del key={k} className="opacity-70">
          {renderInline(match[5], ctx, `${k}-s`)}
        </del>,
      );
    } else if (match[6]) {
      nodes.push(
        <em key={k} className="italic">
          {renderInline(match[6], ctx, `${k}-i`)}
        </em>,
      );
    } else {
      pushPlainText(full);
    }

    lastIdx = match.index + full.length;
    match = pattern.exec(text);
  }

  if (lastIdx < text.length) {
    pushPlainText(text.slice(lastIdx));
  }
  return nodes;
}

export const MarkdownRenderer: React.FC<MarkdownRendererProps> = ({
  content,
  citations,
  activeCitationIndex,
  onCitationClick,
  className = '',
}) => {
  const citationMap = new Map<number, KBCitation>();
  if (citations) {
    for (const c of citations) {
      citationMap.set(c.index, c);
    }
  }
  const ctx: InlineContext = {
    citationMap,
    activeCitationIndex,
    onCitationClick,
    enableCitations: Boolean(onCitationClick || (citations && citations.length > 0)),
  };

  const normalized = (content || '').replace(/\r\n/g, '\n');
  const lines = normalized.split('\n');
  const blocks: React.ReactNode[] = [];

  let i = 0;
  let blockKey = 0;

  while (i < lines.length) {
    const line = lines[i];

    // Fenced code block
    const fenceMatch = /^```([A-Za-z0-9_+-]*)\s*$/.exec(line.trim());
    if (fenceMatch) {
      const lang = fenceMatch[1] || '';
      const codeLines: string[] = [];
      i += 1;
      while (i < lines.length && !lines[i].trim().startsWith('```')) {
        codeLines.push(lines[i]);
        i += 1;
      }
      if (i < lines.length) i += 1; // consume closing ```
      blocks.push(<CodeBlock key={`b-${blockKey++}`} language={lang} code={codeLines.join('\n')} />);
      continue;
    }

    // Blank line
    if (!line.trim()) {
      i += 1;
      continue;
    }

    // Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(line.trim())) {
      blocks.push(<hr key={`b-${blockKey++}`} className="my-3 border-slate-200 dark:border-slate-800" />);
      i += 1;
      continue;
    }

    // Heading
    const headingMatch = /^(#{1,4})\s+(.+)$/.exec(line);
    if (headingMatch) {
      const level = headingMatch[1].length;
      const text = headingMatch[2];
      const k = `b-${blockKey++}`;
      const sizeClass =
        level === 1
          ? 'text-lg font-bold mt-4 mb-2'
          : level === 2
            ? 'text-base font-semibold mt-3.5 mb-1.5'
            : level === 3
              ? 'text-sm font-semibold mt-3 mb-1'
              : 'text-xs font-semibold uppercase tracking-wide mt-2.5 mb-1';
      blocks.push(
        <div key={k} className={`${sizeClass} text-slate-900 dark:text-slate-100`}>
          {renderInline(text, ctx, k)}
        </div>,
      );
      i += 1;
      continue;
    }

    // Blockquote
    if (line.trim().startsWith('>')) {
      const quoteLines: string[] = [];
      while (i < lines.length && lines[i].trim().startsWith('>')) {
        quoteLines.push(lines[i].replace(/^\s*>\s?/, ''));
        i += 1;
      }
      const k = `b-${blockKey++}`;
      blocks.push(
        <blockquote
          key={k}
          className="my-2 border-l-2 border-sky-500/60 bg-sky-500/5 px-3 py-1.5 text-slate-600 dark:text-slate-300"
        >
          {quoteLines.map((ql, qIdx) => (
            <p key={qIdx} className="leading-relaxed">
              {renderInline(ql, ctx, `${k}-${qIdx}`)}
            </p>
          ))}
        </blockquote>,
      );
      continue;
    }

    // GFM Table
    if (
      line.includes('|') &&
      i + 1 < lines.length &&
      /^\s*\|?(\s*:?-+:?\s*\|)+\s*:?-+:?\s*\|?\s*$/.test(lines[i + 1])
    ) {
      const parseRow = (row: string) =>
        row
          .trim()
          .replace(/^\|/, '')
          .replace(/\|$/, '')
          .split('|')
          .map((c) => c.trim());
      const headers = parseRow(line);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].includes('|') && lines[i].trim() !== '') {
        rows.push(parseRow(lines[i]));
        i += 1;
      }
      const k = `b-${blockKey++}`;
      blocks.push(
        <div key={k} className="my-2.5 overflow-x-auto rounded-lg border border-slate-200 dark:border-slate-800">
          <table className="min-w-full border-collapse text-xs">
            <thead className="bg-slate-100 dark:bg-slate-900">
              <tr>
                {headers.map((h, hi) => (
                  <th
                    key={hi}
                    className="border-b border-slate-200 px-3 py-2 text-left font-semibold text-slate-700 dark:border-slate-800 dark:text-slate-200"
                  >
                    {renderInline(h, ctx, `${k}-h-${hi}`)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((r, ri) => (
                <tr key={ri} className="border-b border-slate-200/60 last:border-b-0 dark:border-slate-800/60">
                  {headers.map((_, ci) => (
                    <td key={ci} className="px-3 py-1.5 text-slate-700 dark:text-slate-300">
                      {renderInline(r[ci] ?? '', ctx, `${k}-r-${ri}-${ci}`)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }

    // Unordered list
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*+]\s+/, ''));
        i += 1;
      }
      const k = `b-${blockKey++}`;
      blocks.push(
        <ul key={k} className="my-1.5 space-y-1 pl-5 list-disc">
          {items.map((item, idx) => {
            const taskMatch = /^\[( |x|X)\]\s+(.*)$/.exec(item);
            if (taskMatch) {
              const checked = taskMatch[1].toLowerCase() === 'x';
              return (
                <li key={idx} className="list-none -ml-5 flex items-start gap-2 leading-relaxed">
                  <input
                    type="checkbox"
                    checked={checked}
                    readOnly
                    className="mt-1 rounded border-slate-400 accent-sky-500"
                  />
                  <span className={checked ? 'line-through opacity-70' : ''}>
                    {renderInline(taskMatch[2], ctx, `${k}-${idx}`)}
                  </span>
                </li>
              );
            }
            return (
              <li key={idx} className="leading-relaxed">
                {renderInline(item, ctx, `${k}-${idx}`)}
              </li>
            );
          })}
        </ul>,
      );
      continue;
    }

    // Ordered list
    if (/^\s*\d+\.\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+\.\s+/, ''));
        i += 1;
      }
      const k = `b-${blockKey++}`;
      blocks.push(
        <ol key={k} className="my-1.5 space-y-1 pl-5 list-decimal">
          {items.map((item, idx) => (
            <li key={idx} className="leading-relaxed">
              {renderInline(item, ctx, `${k}-${idx}`)}
            </li>
          ))}
        </ol>,
      );
      continue;
    }

    // Paragraph
    const paraLines: string[] = [line];
    i += 1;
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !/^(#{1,4}\s|```|>\s?|\s*[-*+]\s+|\s*\d+\.\s+|(-{3,}|\*{3,}|_{3,})$)/.test(lines[i])
    ) {
      paraLines.push(lines[i]);
      i += 1;
    }
    const k = `b-${blockKey++}`;
    blocks.push(
      <p key={k} className="my-1.5 leading-relaxed whitespace-pre-wrap break-words">
        {renderInline(paraLines.join('\n'), ctx, k)}
      </p>,
    );
  }

  return (
    <div className={`text-sm text-slate-700 dark:text-slate-200 ${className}`}>
      {blocks}
    </div>
  );
};
