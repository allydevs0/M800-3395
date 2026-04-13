export namespace main {
	
	export class DPIStage {
	    value: number;
	    color: string;
	
	    static createFrom(source: any = {}) {
	        return new DPIStage(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.value = source["value"];
	        this.color = source["color"];
	    }
	}
	export class ProfileData {
	    name: string;
	    dpiStages: DPIStage[];
	    activeDpi: number;
	    lightMode: number;
	    lightSpeed: number;
	    color: string;
	    buttons: number[];
	
	    static createFrom(source: any = {}) {
	        return new ProfileData(source);
	    }
	
	    constructor(source: any = {}) {
	        if ('string' === typeof source) source = JSON.parse(source);
	        this.name = source["name"];
	        this.dpiStages = this.convertValues(source["dpiStages"], DPIStage);
	        this.activeDpi = source["activeDpi"];
	        this.lightMode = source["lightMode"];
	        this.lightSpeed = source["lightSpeed"];
	        this.color = source["color"];
	        this.buttons = source["buttons"];
	    }
	
		convertValues(a: any, classs: any, asMap: boolean = false): any {
		    if (!a) {
		        return a;
		    }
		    if (a.slice && a.map) {
		        return (a as any[]).map(elem => this.convertValues(elem, classs));
		    } else if ("object" === typeof a) {
		        if (asMap) {
		            for (const key of Object.keys(a)) {
		                a[key] = new classs(a[key]);
		            }
		            return a;
		        }
		        return new classs(a);
		    }
		    return a;
		}
	}

}

