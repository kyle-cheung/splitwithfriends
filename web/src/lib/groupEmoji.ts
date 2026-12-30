export interface GroupEmojiItem {
  emoji: string;
  label: string;
  keywords: string;
}

export interface GroupEmojiCategory {
  id: 'fun' | 'trips' | 'food' | 'nights' | 'home';
  label: string;
  items: readonly GroupEmojiItem[];
}

export const GROUP_EMOJI_CATEGORIES: readonly GroupEmojiCategory[] = [
  {
    id: 'fun',
    label: 'Smileys & Vibes',
    items: [
      { emoji: '😎', label: 'Cool', keywords: 'cool sunglasses vibe squad crew chill' },
      { emoji: '🥳', label: 'Partying face', keywords: 'party celebrate birthday fun hype' },
      { emoji: '🤩', label: 'Star-struck', keywords: 'excited amazed wow awesome stars' },
      { emoji: '😂', label: 'Laughing', keywords: 'funny laugh lol haha friends' },
      { emoji: '🤠', label: 'Cowboy', keywords: 'cowboy yeehaw rodeo austin nashville texas' },
      { emoji: '🤪', label: 'Zany face', keywords: 'wild crazy silly chaotic trip' },
      { emoji: '🥰', label: 'Smiling with hearts', keywords: 'love couple date cute romantic' },
      { emoji: '🫶', label: 'Heart hands', keywords: 'love friends besties crew heart' },
      { emoji: '🔥', label: 'Fire', keywords: 'fire lit hot epic banger' },
      { emoji: '⚡️', label: 'Lightning', keywords: 'fast energy vibe spark electric' },
      { emoji: '🌈', label: 'Rainbow', keywords: 'rainbow pride colorful bright happy' },
      { emoji: '🚀', label: 'Rocket', keywords: 'launch rocket blast off fast startup' },
      { emoji: '🦄', label: 'Unicorn', keywords: 'unicorn magic rare fantasy fun' },
      { emoji: '🐸', label: 'Frog', keywords: 'frog cute animal nature fun' },
      { emoji: '🦖', label: 'T-Rex', keywords: 'dinosaur trex dino fun rawr' },
      { emoji: '👻', label: 'Ghost', keywords: 'ghost halloween spooky boo' },
      { emoji: '👑', label: 'Crown', keywords: 'king queen vip royal boss' },
      { emoji: '💎', label: 'Gem', keywords: 'gem diamond fancy luxury' },
      { emoji: '🍀', label: 'Four leaf clover', keywords: 'lucky clover green st patrick vegas' },
      { emoji: '🎯', label: 'Bullseye', keywords: 'target goal darts games focus' },
      { emoji: '🎸', label: 'Guitar', keywords: 'rock band music jam concert' },
      { emoji: '🏄', label: 'Surfing', keywords: 'surf wave beach ocean california' },
      { emoji: '🧸', label: 'Teddy bear', keywords: 'cozy cute bear family kids' },
      { emoji: '✨', label: 'Sparkles', keywords: 'sparkles magic misc club friends' },
    ],
  },
  {
    id: 'trips',
    label: 'Trips & Places',
    items: [
      { emoji: '🗼', label: 'Tokyo tower', keywords: 'tokyo japan tower travel trip city' },
      { emoji: '✈️', label: 'Airplane', keywords: 'flight travel trip vacation holiday airport europe asia' },
      { emoji: '🏝️', label: 'Island', keywords: 'beach bali hawaii maui surf island miami resort tropical' },
      { emoji: '🏔️', label: 'Mountain', keywords: 'ski snow whistler aspen banff mountain hike tahoe alps' },
      { emoji: '⛺️', label: 'Tent', keywords: 'camp camping cabin lake woods outdoors nature' },
      { emoji: '🚗', label: 'Car', keywords: 'road trip drive van carpool rental gas' },
      { emoji: '🚂', label: 'Train', keywords: 'train rail eurostar transit shinkansen commute' },
      { emoji: '🗺️', label: 'World map', keywords: 'map itinerary travel tour roadtrip' },
      { emoji: '🧭', label: 'Compass', keywords: 'explore adventure trek weekend getaway' },
      { emoji: '🗽', label: 'Statue of Liberty', keywords: 'nyc new york manhattan brooklyn city' },
      { emoji: '⛩️', label: 'Shrine', keywords: 'japan kyoto osaka shibuya temple torii' },
      { emoji: '🎡', label: 'Ferris wheel', keywords: 'london carnival theme park fair attraction' },
      { emoji: '🚢', label: 'Ship', keywords: 'cruise ferry boat yacht sail ocean' },
      { emoji: '🏨', label: 'Hotel', keywords: 'hotel stay airbnb hostel lodge accommodation' },
      { emoji: '🌅', label: 'Sunrise', keywords: 'sunset getaway coastal weekend escape' },
      { emoji: '🎒', label: 'Backpack', keywords: 'backpack hike trail hostel excursion' },
    ],
  },
  {
    id: 'food',
    label: 'Food & Drinks',
    items: [
      { emoji: '🍜', label: 'Noodles', keywords: 'ramen pho vietnam noodle soup udon asian' },
      { emoji: '🍣', label: 'Sushi', keywords: 'sushi omakase sashimi japanese seafood' },
      { emoji: '🍕', label: 'Pizza', keywords: 'pizza italy rome pasta italian slice' },
      { emoji: '🌮', label: 'Taco', keywords: 'taco mexico cancun cdmx mexican burrito salsa' },
      { emoji: '🍽️', label: 'Dining', keywords: 'dinner lunch brunch food restaurant supper feast bbq' },
      { emoji: '☕️', label: 'Coffee', keywords: 'coffee cafe matcha espresso latte tea' },
      { emoji: '🥐', label: 'Croissant', keywords: 'paris france croissant bakery pastry breakfast' },
      { emoji: '🍔', label: 'Burger', keywords: 'burger diner fries fast food grill' },
      { emoji: '🍦', label: 'Ice cream', keywords: 'ice cream gelato dessert sweet treat' },
      { emoji: '🍱', label: 'Bento', keywords: 'bento lunch box takeout meal' },
      { emoji: '🧋', label: 'Bubble tea', keywords: 'boba bubble tea milk tea drink' },
      { emoji: '🥗', label: 'Salad', keywords: 'salad healthy bowls brunch green' },
      { emoji: '🥟', label: 'Dumpling', keywords: 'dumpling dim sum gyoza chinese' },
      { emoji: '🥩', label: 'Steak', keywords: 'steak bbq grill barbecue meat kbbq' },
      { emoji: '🍰', label: 'Cake', keywords: 'cake dessert sweet bakery celebration' },
      { emoji: '🍳', label: 'Breakfast', keywords: 'breakfast eggs brunch morning diner' },
    ],
  },
  {
    id: 'nights',
    label: 'Nights & Fun',
    items: [
      { emoji: '🍸', label: 'Cocktail', keywords: 'night downtown cocktail bar club drinks pub lounge' },
      { emoji: '🍺', label: 'Beer', keywords: 'beer brewery taproom pint ale pub' },
      { emoji: '🍷', label: 'Wine', keywords: 'wine vineyard napa tasting winery' },
      { emoji: '🥂', label: 'Champagne', keywords: 'wedding bach bachelorette bridal honeymoon celebrate champagne toast' },
      { emoji: '🪩', label: 'Mirror ball', keywords: 'disco club dance party nightlife' },
      { emoji: '🎵', label: 'Music', keywords: 'concert music festival coachella show gig live' },
      { emoji: '🎂', label: 'Birthday cake', keywords: 'birthday bday party anniversary' },
      { emoji: '🎲', label: 'Dice', keywords: 'poker game board games casino night' },
      { emoji: '🎳', label: 'Bowling', keywords: 'bowling alley arcade hangout' },
      { emoji: '🎾', label: 'Tennis', keywords: 'tennis pickleball sport court match' },
      { emoji: '⛳️', label: 'Golf', keywords: 'golf course tee outing' },
      { emoji: '🎬', label: 'Movies', keywords: 'movie cinema film theater screening' },
      { emoji: '🎤', label: 'Karaoke', keywords: 'karaoke mic singing comedy standup' },
      { emoji: '🎟️', label: 'Tickets', keywords: 'tickets event show theater stadium' },
      { emoji: '🏀', label: 'Basketball', keywords: 'basketball sports game arena league' },
      { emoji: '🎉', label: 'Party popper', keywords: 'celebration party event reunion holiday' },
    ],
  },
  {
    id: 'home',
    label: 'Home & Everyday',
    items: [
      { emoji: '🏠', label: 'House', keywords: 'house home apt apartment roommate rent flat utilities condo' },
      { emoji: '🛒', label: 'Shopping cart', keywords: 'grocery groceries costco market supermarket pantry' },
      { emoji: '🐾', label: 'Paw prints', keywords: 'pet dog cat puppy vet animal' },
      { emoji: '🎁', label: 'Gift', keywords: 'gift present secret santa registry' },
      { emoji: '🌿', label: 'Herb', keywords: 'garden plants lawn yard green' },
      { emoji: '🏋️', label: 'Fitness', keywords: 'gym workout fitness class training' },
      { emoji: '💐', label: 'Bouquet', keywords: 'flowers bridal shower event celebration' },
      { emoji: '💼', label: 'Briefcase', keywords: 'work office offsite team company business' },
    ],
  },
] as const;

const FALLBACK_EMOJI_POOL = [
  '😎',
  '✨',
  '✈️',
  '🍜',
  '🍸',
  '🏝️',
  '🏔️',
  '🥂',
  '☕️',
  '🎲',
  '🪩',
  '🚀',
] as const;

interface KeywordRule {
  pattern: RegExp;
  emoji: string;
}

// Ordered specifically before general so e.g. "Tokyo Trip" -> 🗼 and "Sushi Night" -> 🍣.
const KEYWORD_RULES: readonly KeywordRule[] = [
  { pattern: /\btokyo\b/i, emoji: '🗼' },
  { pattern: /\b(japan|kyoto|osaka|shibuya)\b/i, emoji: '⛩️' },
  { pattern: /\b(vietnam|pho|ramen|noodles?)\b/i, emoji: '🍜' },
  { pattern: /\b(sushi|omakase)\b/i, emoji: '🍣' },
  { pattern: /\b(paris|france|croissants?)\b/i, emoji: '🥐' },
  { pattern: /\b(italy|rome|pizzas?|pasta)\b/i, emoji: '🍕' },
  { pattern: /\b(mexico|tacos?|cdmx)\b/i, emoji: '🌮' },
  { pattern: /\b(beach(es)?|bali|hawaii|maui|surf(ing)?|islands?|miami|cancun)\b/i, emoji: '🏝️' },
  { pattern: /\b(ski(ing)?|snow(board)?|whistler|aspen|banff|mountains?|hik(e|ing)|tahoe|alps)\b/i, emoji: '🏔️' },
  { pattern: /\b(camp(ing)?|cabins?|lakes?|woods)\b/i, emoji: '⛺️' },
  { pattern: /\b(road\s*trips?|road|drive|driving|van)\b/i, emoji: '🚗' },
  { pattern: /\b(trains?|rail|eurostar)\b/i, emoji: '🚂' },
  { pattern: /\b(boba|bubble\s*tea)\b/i, emoji: '🧋' },
  { pattern: /\b(coffee|cafes?|matcha|baker(y|ies))\b/i, emoji: '☕️' },
  { pattern: /\b(beers?|brewer(y|ies)|taprooms?)\b/i, emoji: '🍺' },
  { pattern: /\b(wines?|vineyards?|napa)\b/i, emoji: '🍷' },
  { pattern: /\b(weddings?|bach|bachelorette|bridal|honeymoon|celebrat(e|ion)|champagne)\b/i, emoji: '🥂' },
  { pattern: /\b(birthdays?|bday|part(y|ies))\b/i, emoji: '🎂' },
  { pattern: /\b(concerts?|music|festivals?|coachella|shows?)\b/i, emoji: '🎵' },
  { pattern: /\b(golf(ing)?)\b/i, emoji: '⛳️' },
  { pattern: /\b(tennis|pickleball|sports?|gym)\b/i, emoji: '🎾' },
  { pattern: /\b(poker|games?|board)\b/i, emoji: '🎲' },
  { pattern: /\b(movies?|cinema|films?)\b/i, emoji: '🎬' },
  { pattern: /\b(grocer(y|ies)|costco|markets?|supermarkets?)\b/i, emoji: '🛒' },
  { pattern: /\b(houses?|homes?|apts?|apartments?|roommates?|rent|flats?|utilities|condos?)\b/i, emoji: '🏠' },
  { pattern: /\b(work|office|offsite|teams?)\b/i, emoji: '💼' },
  { pattern: /\b(pets?|dogs?|cats?)\b/i, emoji: '🐾' },
  { pattern: /\b(dinners?|lunch(es)?|brunch(es)?|food|restaurants?|suppers?|feasts?|bbq)\b/i, emoji: '🍽️' },
  { pattern: /\b(nights?|downtown|cocktails?|bars?|clubs?|drinks?|pubs?|lounges?)\b/i, emoji: '🍸' },
  { pattern: /\b(trips?|travel|vacations?|flights?|holidays?|lisbon|london|nyc|seoul|bangkok|barcelona)\b/i, emoji: '✈️' },
];

export function inferGroupEmoji(name: string, seed?: string): string {
  const normalized = name.trim();
  if (normalized) {
    for (const rule of KEYWORD_RULES) {
      if (rule.pattern.test(normalized)) {
        return rule.emoji;
      }
    }
  }

  const hashInput = normalized.toLowerCase() || (seed && seed.trim()) || 'receipt-club';
  let hash = 0;
  for (let i = 0; i < hashInput.length; i++) {
    hash = (hash * 31 + hashInput.charCodeAt(i)) | 0;
  }
  return FALLBACK_EMOJI_POOL[Math.abs(hash) % FALLBACK_EMOJI_POOL.length];
}

export function resolveGroupEmoji(group: {
  id?: string;
  name: string;
  emoji?: string;
}): string {
  const explicit = group.emoji?.trim();
  if (explicit) return explicit;
  return inferGroupEmoji(group.name, group.id);
}
