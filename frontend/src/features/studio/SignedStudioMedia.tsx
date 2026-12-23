import React, { useEffect, useLayoutEffect, useRef, useState } from "react";
import { Loader2 } from "lucide-react";
import { useSignedMediaURL } from "../../lib/hooks/useSignedMediaURL";

function useMediaInViewport(lazy: boolean): {
  containerRef: React.RefObject<HTMLDivElement>;
  inView: boolean;
} {
  const containerRef = useRef<HTMLDivElement>(null);
  const [observedInView, setObservedInView] = useState(
    () => !lazy || typeof IntersectionObserver === "undefined"
  );

  useEffect(() => {
    if (!lazy || typeof IntersectionObserver === "undefined") {
      return;
    }
    const el = containerRef.current;
    if (!el) return;
    const observer = new IntersectionObserver(
      (entries) => {
        const entry = entries[0];
        if (entry) {
          setObservedInView(entry.isIntersecting);
        }
      },
      { rootMargin: "120px" }
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, [lazy]);

  return {
    containerRef,
    inView: !lazy || typeof IntersectionObserver === "undefined" || observedInView,
  };
}

function useDecoderCleanup(
  mediaRef: React.RefObject<HTMLMediaElement | null>,
  activeSrc: string | null,
  assetId?: string
) {
  const active = Boolean(activeSrc);
  useLayoutEffect(() => {
    const el = mediaRef.current;
    if (!el || !activeSrc) return;
    const previous = el.getAttribute("src");
    if (previous === activeSrc) return;
    const time = el.currentTime;
    const resume = !el.paused && !el.ended;
    const restore = () => {
      if (!previous) return;
      if (time > 0) el.currentTime = time;
      if (resume) void el.play().catch(() => {});
    };
    el.addEventListener("loadedmetadata", restore, { once: true });
    el.src = activeSrc;
    return () => el.removeEventListener("loadedmetadata", restore);
  }, [mediaRef, activeSrc, assetId]);

  useLayoutEffect(() => {
    const el = mediaRef.current;
    return () => {
      if (!el) return;
      el.pause();
      el.removeAttribute("src");
      if (typeof el.load === "function") {
        el.load();
      }
    };
  }, [mediaRef, active, assetId]);
}

export const SignedStudioImage: React.FC<{
  assetId?: string;
  alt: string;
  placeholder: string;
}> = ({ assetId, alt, placeholder }) => {
  const { containerRef, inView } = useMediaInViewport(Boolean(assetId));
  const { url, loading, handleMediaError } = useSignedMediaURL(
    inView && assetId ? assetId : null,
    "preview"
  );
  return (
    <div ref={containerRef} style={{ width: "100%", height: "100%" }}>
      {url && assetId && inView ? (
        <img
          className="studio-media-img"
          src={url}
          alt={alt}
          loading="lazy"
          onError={handleMediaError}
        />
      ) : (
        <div className="studio-media-empty">
          {loading ? <Loader2 size={18} className="animate-spin" /> : placeholder}
        </div>
      )}
    </div>
  );
};

export const SignedStudioVideo: React.FC<{
  assetId?: string;
  placeholder: string;
  large?: boolean;
  lazy?: boolean;
}> = ({ assetId, placeholder, large, lazy = true }) => {
  const { containerRef, inView } = useMediaInViewport(lazy && Boolean(assetId));
  const { url, loading, handleMediaError, mediaRef } = useSignedMediaURL(
    assetId && inView ? assetId : null,
    "preview"
  );
  useDecoderCleanup(mediaRef, url, assetId);

  if (!assetId) {
    return (
      <div
        className={large ? "studio-media-empty studio-media-empty--large" : "studio-media-empty"}
      >
        {placeholder}
      </div>
    );
  }

  return (
    <div ref={containerRef} style={{ width: "100%", height: "100%" }}>
      {!inView || (loading && !url) ? (
        <div
          className={large ? "studio-media-empty studio-media-empty--large" : "studio-media-empty"}
        >
          <Loader2 size={20} className="animate-spin" />
        </div>
      ) : !url ? (
        <div
          className={large ? "studio-media-empty studio-media-empty--large" : "studio-media-empty"}
        >
          {placeholder}
        </div>
      ) : (
        <video
          ref={mediaRef as React.RefObject<HTMLVideoElement>}
          className={large ? "studio-media-video studio-media-video--large" : "studio-media-video"}
          controls
          preload="metadata"
          onError={handleMediaError}
        />
      )}
    </div>
  );
};

export const SignedStudioAudio: React.FC<{ assetId?: string; lazy?: boolean }> = ({
  assetId,
  lazy = true,
}) => {
  const { containerRef, inView } = useMediaInViewport(lazy && Boolean(assetId));
  const { url, handleMediaError, mediaRef } = useSignedMediaURL(
    assetId && inView ? assetId : null,
    "preview"
  );
  useDecoderCleanup(mediaRef, url, assetId);

  if (!assetId) return null;
  return (
    <div ref={containerRef}>
      {inView && url ? (
        <audio
          ref={mediaRef as React.RefObject<HTMLAudioElement>}
          className="studio-media-audio"
          controls
          preload="metadata"
          onError={handleMediaError}
        />
      ) : null}
    </div>
  );
};
