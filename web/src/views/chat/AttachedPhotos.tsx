// Photos that came with one of your messages as `<attached_images>` paths (iOS AttachedImages, Android AttachedPhotos):
// the phone, this composer or Codex's local_image put them on the session's machine, the message carries where. One block
// on your side above the bubble (PhotoGrid: their shapes are not known here, so one alone is a square), each the
// machine's thumbnail (file/thumb; the file itself when the machine draws none); a click opens them in the image viewer,
// whole.
import { useState } from "react";
import { fileDownloadURL, fileThumbURL } from "../../lib/api";
import { getSession } from "../../lib/store";
import { Icon } from "../../ui/icons";
import { ImageViewer } from "./LazyImageViewer";
import { PhotoGrid } from "./PhotoGrid";
import { t } from "../../i18n";

export interface AttachedPhotosProps {
  paths: string[];
  mid: string;
  sid: string;
  /** An explicit directory skips the default panel's session lookup. */
  cwd?: string;
  /** A panel with its own file resources supplies both resolvers and needs no session lookup. */
  resolveThumbURL?: (path: string, size: number) => string;
  resolveDownloadURL?: (path: string, options: { inline?: boolean }) => string;
}

export function AttachedPhotos({ paths, mid, sid, cwd: controlledCWD, resolveThumbURL, resolveDownloadURL }: AttachedPhotosProps) {
  const [open, setOpen] = useState<number | null>(null);
  // per photo: 0 its thumbnail, 1 the file itself (the machine could not draw a thumbnail), 2 neither
  const [failed, setFailed] = useState<Record<string, number>>({});
  if (!paths.length) return null;
  const cwd = controlledCWD ?? (resolveThumbURL && resolveDownloadURL ? undefined : getSession(mid, sid)?.cwd);
  const thumbURL = (path: string) => resolveThumbURL ? resolveThumbURL(path, 256) : fileThumbURL(mid, path, cwd, 256);
  const downloadURL = (path: string) => resolveDownloadURL ? resolveDownloadURL(path, { inline: true }) : fileDownloadURL(mid, path, cwd, { inline: true });
  return (
    <div className="flex w-full flex-col" data-attached-photos>
      <PhotoGrid
        pictures={paths.map((path, i) => ({
          key: path,
          title: path,
          label: t("chat-attachedphotos.photo", { n: i + 1 }),
          open: () => setOpen(i),
          draw: (failed[path] ?? 0) >= 2 ? (
            // the file is gone (or not a picture): a quiet glyph
            <span className="flex size-full items-center justify-center text-ink-3">
              <Icon name="image" size={18} />
            </span>
          ) : (
            <img
              src={failed[path] ? downloadURL(path) : thumbURL(path)}
              alt=""
              loading="lazy"
              decoding="async"
              onError={() => setFailed((f) => ({ ...f, [path]: (f[path] ?? 0) + 1 }))}
              className="size-full object-cover"
            />
          ),
        }))}
      />
      {open !== null && (
        <ImageViewer images={paths.map((path) => ({ id: path, src: downloadURL(path) }))} start={open} onClose={() => setOpen(null)} />
      )}
    </div>
  );
}
