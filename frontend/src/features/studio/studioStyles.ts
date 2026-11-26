export type StudioStyleCategory = "live" | "anim";

export interface StudioStylePreset {
  id: string;
  category: StudioStyleCategory;
  thumbnail: string;
  prompt: string;
}

export const DEFAULT_STYLE_PRESET_ID = "live_premium_drama";

/** Visual style presets and curated English prompt blueprints for Studio projects. */
export const STUDIO_STYLE_PRESETS: readonly StudioStylePreset[] = [
  // ===== Live Action (18) =====
  {
    id: "live_cinematic_ancient",
    category: "live",
    thumbnail: "/style-thumbnails/live_cinematic_ancient.png",
    prompt:
      "Cinematic historical live-action period drama style, studio-grade three-point lighting, intricate period costumes and textures, high-budget prestige TV production quality",
  },
  {
    id: "live_zhang_yimou",
    category: "live",
    thumbnail: "/style-thumbnails/live_zhang_yimou.png",
    prompt:
      "Zhang Yimou film aesthetic, bold saturated monolithic color palette, striking symmetrical framing, grand ceremonial blocking, dramatic visual storytelling",
  },
  {
    id: "live_ancient_xianxia",
    category: "live",
    thumbnail: "/style-thumbnails/live_ancient_xianxia.png",
    prompt:
      "Prestige live-action Xianxia fantasy drama style, luminous soft beauty filter, natural detailed skin texture, sculpted ethereal rim lighting, ultra-crisp HD cinematography",
  },
  {
    id: "live_premium_drama",
    category: "live",
    thumbnail: "/style-thumbnails/live_premium_drama.png",
    prompt:
      "Prestige live-action TV drama style, polished short-drama production aesthetic, master cinematic framing, natural balanced lighting",
  },
  {
    id: "live_cinema",
    category: "live",
    thumbnail: "/style-thumbnails/live_cinema.png",
    prompt:
      "Theatrical live-action feature film style, DaVinci Resolve cinematic color grading, anamorphic depth of field, master composition, rich filmic tones",
  },
  {
    id: "live_spartan",
    category: "live",
    thumbnail: "/style-thumbnails/live_spartan.png",
    prompt:
      "Spartan warrior and gladiator historical epic style, blockbuster live-action scale, harsh dramatic directional light, deep chiaroscuro shadow contrast, gritty bronze-and-dust atmosphere",
  },
  {
    id: "live_bladerunner",
    category: "live",
    thumbnail: "/style-thumbnails/live_bladerunner.png",
    prompt:
      "Blade Runner 2049 neo-noir aesthetic, minimalist brutalist cyberpunk, monochromatic dominant color cast, monumental concrete megastructures, atmospheric fog and drifting particulates, generous negative space",
  },
  {
    id: "live_got",
    category: "live",
    thumbnail: "/style-thumbnails/live_got.png",
    prompt:
      "Game of Thrones medieval fantasy realism, cold slate-and-steel color cast, dark political intrigue atmosphere, weathered tactile textures, desaturated filmic color grade",
  },
  {
    id: "live_breaking_bad",
    category: "live",
    thumbnail: "/style-thumbnails/live_breaking_bad.png",
    prompt:
      "Breaking Bad crime drama cinematography, stark Southwest sun-bleached amber filter, raw handheld grit, intense grounded realism, wide desert framing",
  },
  {
    id: "live_kdrama",
    category: "live",
    thumbnail: "/style-thumbnails/live_kdrama.png",
    prompt:
      "Modern K-Drama commercial romance style, clean glossy digital cinematography, flattering soft key light and glowing skin highlights, warm romantic bokeh atmosphere",
  },
  {
    id: "live_kurosawa",
    category: "live",
    thumbnail: "/style-thumbnails/live_kurosawa.png",
    prompt:
      "Akira Kurosawa classical cinema aesthetic, high-contrast black-and-white monochrome, visceral weather elements (wind, heavy rain, swirling dust), dynamic multi-plane blocking, dramatic chiaroscuro, epic humanist scale",
  },
  {
    id: "live_nolan",
    category: "live",
    thumbnail: "/style-thumbnails/live_nolan.png",
    prompt:
      "Christopher Nolan IMAX large-format live-action style, cool steel-blue and slate palette, razor-sharp optical clarity, heavy austere mood, disciplined practical lighting",
  },
  {
    id: "live_tarantino",
    category: "live",
    thumbnail: "/style-thumbnails/live_tarantino.png",
    prompt:
      "Quentin Tarantino pulp cinema aesthetic, punchy 35mm contrast, stylized tension, bold low-angle framing, vivid saturated highlights",
  },
  {
    id: "live_lynch",
    category: "live",
    thumbnail: "/style-thumbnails/live_lynch.png",
    prompt:
      "David Lynch surrealist neo-noir aesthetic, deceptively mundane Americana concealing eerie unsettling absurdity, uncanny red-curtain tension, haunting dreamlike nightmare mood",
  },
  {
    id: "live_anderson",
    category: "live",
    thumbnail: "/style-thumbnails/live_anderson.png",
    prompt:
      "Wes Anderson storybook whimsy style, pastel macaron candy color palette, deadpan centered one-point symmetry, flat curated production design",
  },
  {
    id: "live_wong",
    category: "live",
    thumbnail: "/style-thumbnails/live_wong.png",
    prompt:
      "Wong Kar-wai Hong Kong cinema aesthetic, languid romantic longing, step-printed motion blur, heavy warm 35mm film grain, neon-lit urban solitude",
  },
  {
    id: "live_shaw",
    category: "live",
    thumbnail: "/style-thumbnails/live_shaw.png",
    prompt:
      "Classic Hong Kong wuxia and Shaw Brothers studio style, vintage technicolor swordplay aesthetic, dramatic theatrical fog, crisp martial-arts staging",
  },
  {
    id: "live_cyberpunk",
    category: "live",
    thumbnail: "/style-thumbnails/live_cyberpunk.png",
    prompt:
      "Live-action cyberpunk cinema style, rain-slicked neon metropolis, anamorphic lens flares, wet asphalt reflections, ultra-crisp cinematic detail",
  },
  // ===== Animation (18) =====
  {
    id: "anim_3d_cg",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_3d_cg.png",
    prompt:
      "Photorealistic 3D game cinematic CG, Unreal Engine 5 path-traced rendering, physically based materials, volumetric studio lighting",
  },
  {
    id: "anim_cn_3d",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_cn_3d.png",
    prompt:
      "Chinese Xianxia 3D donghua CG style, Unreal Engine cinematic rendering, flowing silk cloth physics, ornate fantasy armor and ethereal mist lighting",
  },
  {
    id: "anim_kyoto",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_kyoto.png",
    prompt:
      "Kyoto Animation and Taichi Ishidate 2D anime style, soft diffused sunlight, delicate cel shading, expressive subtle facial acting, clean ultra-fine ink linework",
  },
  {
    id: "anim_arcane",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_arcane.png",
    prompt:
      "Stylized hand-painted oil brushwork 3D cel-shaded style inspired by Fortiche / Arcane, sculptural painterly textures, bold rim lighting, dramatic chromatic contrast",
  },
  {
    id: "anim_us_3d",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_us_3d.png",
    prompt:
      "Modern American 3D animated feature film style, stylized expressive character appeal, subsurface skin scattering, Unreal Engine cinematic global illumination",
  },
  {
    id: "anim_ink_wushan",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_ink_wushan.png",
    prompt:
      "Hardcore traditional 2D ink-wash action anime inspired by Fog Hill of Five Elements, raw ferocious dry-brush calligraphy strokes, explosive dynamic tension",
  },
  {
    id: "anim_ink_papercut",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_ink_papercut.png",
    prompt:
      "Traditional 2D ink-wash and folk papercut martial-arts style inspired by Fog Hill of Five Elements, raw dry-brush strokes with rich mineral pigment washes, fluid kung-fu choreography",
  },
  {
    id: "anim_felt",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_felt.png",
    prompt:
      "Handcrafted needle-felted wool stop-motion animation style, visible fine felt fibers, miniature practical studio lighting, cozy tactile storytelling, shallow macro depth of field",
  },
  {
    id: "anim_clay",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_clay.png",
    prompt:
      "Artisan claymation stop-motion animation style, subtle sculptural clay textures and craft surface details, tactile miniature set lighting, expressive framing",
  },
  {
    id: "anim_jp_horror",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_jp_horror.png",
    prompt:
      "Low-saturation Japanese psychological horror anime aesthetic, sickly muted shadows, eerie stillness, stark claustrophobic framing",
  },
  {
    id: "anim_kr_webtoon",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_kr_webtoon.png",
    prompt:
      "High-polish Korean webtoon semi-realistic anime style, clean smooth linework, luminous gradient cel shading, glossy skin highlights, pastel romantic lighting, expressive emotional close-up framing",
  },
  {
    id: "anim_zzz",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_zzz.png",
    prompt:
      "Next-gen crisp 3D cel-shading style inspired by Zenless Zone Zero, ultra-clean anime linework with fluid dynamic 3D camera motion, custom-sculpted facial shadow normals balanced from every angle",
  },
  {
    id: "anim_ghibli",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_ghibli.png",
    prompt:
      "Studio Ghibli and Hayao Miyazaki hand-drawn animation aesthetic, lush gouache painted backgrounds, nostalgic golden warmth, whimsical natural atmosphere",
  },
  {
    id: "anim_demon_slayer",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_demon_slayer.png",
    prompt:
      "Ufotable / Demon Slayer anime aesthetic, bold dynamic ink outlines, painterly elemental VFX slashes blended with 3D camera choreography, dramatic night contrast",
  },
  {
    id: "anim_cyberpunk",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_cyberpunk.png",
    prompt:
      "Cinematic cyberpunk anime film style, neon chrome reflections, atmospheric smog and holographic glow, razor-sharp ultra-HD cel rendering",
  },
  {
    id: "anim_bloodborne",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_bloodborne.png",
    prompt:
      "Bloodborne dark Victorian Gothic horror CG aesthetic, Lovecraftian eldritch architecture, cold creeping mist, damp cobblestones, desaturated silver-moon palette, Unreal Engine realism",
  },
  {
    id: "anim_itojunji",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_itojunji.png",
    prompt:
      "Junji Ito uncanny horror manga-anime aesthetic, razor-sharp dense crosshatching ink lines, matte analog paper grain, oppressive dread and creeping psychological suspense",
  },
  {
    id: "anim_90s_retro",
    category: "anim",
    thumbnail: "/style-thumbnails/anim_90s_retro.png",
    prompt:
      "1990s retro cel-painted anime aesthetic inspired by Shinichiro Watanabe and Kenji Kamiyama, rich layered analog film shading, crisp hand-inked silhouettes, moody atmospheric nostalgia",
  },
] as const;

export function getStylePresetsByCategory(category: StudioStyleCategory): StudioStylePreset[] {
  return STUDIO_STYLE_PRESETS.filter((preset) => preset.category === category);
}

export function findStylePresetByPrompt(prompt: string): StudioStylePreset | undefined {
  const normalized = prompt.trim();
  if (!normalized) return undefined;
  return STUDIO_STYLE_PRESETS.find((preset) => preset.prompt.trim() === normalized);
}
